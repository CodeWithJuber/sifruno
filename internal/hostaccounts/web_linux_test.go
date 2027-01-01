//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"sifruno/internal/olsweb"
)

func TestWebACLLayout(t *testing.T) {
	b := webACL(992, 5)
	if len(b) != 4+5*8 || binary.LittleEndian.Uint32(b) != aclVersion {
		t.Fatalf("length %d", len(b))
	}
	type entry struct {
		tag, perm uint16
		id        uint32
	}
	want := []entry{{aclUserObj, 7, aclUndefined}, {aclUser, 5, 992}, {aclGroupObj, 5, aclUndefined}, {aclMask, 5, aclUndefined}, {aclOther, 0, aclUndefined}}
	for i, w := range want {
		off := 4 + i*8
		got := entry{binary.LittleEndian.Uint16(b[off:]), binary.LittleEndian.Uint16(b[off+2:]), binary.LittleEndian.Uint32(b[off+4:])}
		if got != w {
			t.Fatalf("entry %d: %+v want %+v", i, got, w)
		}
	}
	if webACL(992, 1)[4+8+2] != 1 {
		t.Fatal("home entry must be traverse only")
	}
}

// The web server's user, as --web-user names it: its UID for the ACLs, and
// its own name and its group's for the panel's challenge vhost, which
// OpenLiteSpeed's config test warns about without them.
func TestWebIdentity(t *testing.T) {
	users := []nativeUser{{Username: "root", UID: 0, GID: 0}, {Username: "nobody", UID: 65534, GID: 65534}, {Username: "twice", UID: 70, GID: 70}, {Username: "twice", UID: 71, GID: 71}, {Username: "lost", UID: 72, GID: 4242}}
	groups := []nativeGroup{{Name: "root", GID: 0}, {Name: "nobody", GID: 65534}, {Name: "twice", GID: 70}}
	if uid, group, ok := webIdentity(users, groups, "nobody"); !ok || uid != 65534 || group != "nobody" {
		t.Fatalf("nobody: %d %q %v", uid, group, ok)
	}
	for _, name := range []string{"root", "twice", "lost", "absent", ""} {
		if uid, group, ok := webIdentity(users, groups, name); ok {
			t.Errorf("%q accepted: %d %q", name, uid, group)
		}
	}
}

func TestIncludeAndQuotaParsing(t *testing.T) {
	if !includesSifruno([]byte("serverName x\n  include   /usr/local/lsws/conf/sifruno.conf  \n")) {
		t.Fatal("include line not found")
	}
	for _, bad := range []string{"#include /usr/local/lsws/conf/sifruno.conf\n", "include /usr/local/lsws/conf/sifruno.conf.bak\n", ""} {
		if includesSifruno([]byte(bad)) {
			t.Fatalf("%q accepted", bad)
		}
	}
	on := "User quota state on /home (/dev/vdb)\n  Accounting: ON\n  Enforcement: ON\n  Inode: #131 (2 blocks, 2 extents)\n"
	if !userQuotaOn([]byte(on)) {
		t.Fatal("enforced quota not recognised")
	}
	if userQuotaOn([]byte("User quota state on /home (/dev/vdb)\n  Accounting: ON\n  Enforcement: OFF\n")) || userQuotaOn(nil) {
		t.Fatal("unenforced quota accepted")
	}
}

func TestOLSTestScopesToChangedVhosts(t *testing.T) {
	stock := "2026-11-22 23:22:09.686429 [WARN] [14944] [config:server:vhosts:vhost:Example] Uid of /usr/local/lsws/Example/html/ is 0, smaller than minimum requirement 11, use server uid!\n"
	mine, other := olsweb.NamePrefix+"uaaaa", olsweb.NamePrefix+"ubbbb"
	tenant := func(level, vhost string) string {
		return "2026-11-23 16:00:00.000001 [" + level + "] [1] [config:server:vhosts:vhost:" + vhost + "] path /home/x/public_html/ does not exist\n"
	}
	docrootGone := func(vhost string) string {
		return "2026-11-23 00:00:00.000000 [WARN] [1] [config:server:vhosts:vhost:" + vhost + "] configuration failed!\n" +
			"2026-11-23 00:00:00.000000 [WARN] [1] Path for document root is not accessible: /home/brk55596/public_html/\n"
	}
	changed := map[string]bool{mine: true, other: false}
	cases := []struct {
		name string
		out  string
		code int
		ok   bool
	}{
		{"clean", "", 0, true},
		{"stock warning", stock, 1, true},
		{"another tenant's warning", stock + tenant("WARN", other), 1, true},
		{"another tenant's error", tenant("ERROR", other), 2, true},
		{"this change's warning", tenant("WARN", mine), 1, false},
		{"this change's error", tenant("ERROR", mine), 2, false},
		{"server error", "2026-11-23 16:00:00.000001 [ERROR] [1] [config:server:listeners:sifruno] address in use\n", 2, false},
		{"error without context", "2026-11-23 16:00:00.000001 [ERROR] [1] bad config\n", 2, false},
		{"exit 2 with no error line", stock, 2, false},
		{"unknown exit", "", 3, false},
		// The messages OpenLiteSpeed 1.9.4 printed on the dev VM after a
		// tenant moved public_html away (time and process ID are
		// placeholders): two warnings, one without a context.
		{"another tenant's missing docroot", stock + docrootGone(other), 1, true},
		{"this change's missing docroot", stock + docrootGone(mine), 1, false},
	}
	for _, c := range cases {
		if got := olsTestPasses([]byte(c.out), c.code, changed, nil, nil); got != c.ok {
			t.Errorf("%s: passes %v, want %v", c.name, got, c.ok)
		}
	}
	for in, want := range map[string]string{
		"[config:server:vhosts:vhost:Example]":          "Example",
		"[config:server:vhosts:vhost:sifruno-ua:ctx:/]": "sifruno-ua",
		"[config:server:listeners:Default]":             "",
		"config:server:vhosts:vhost:Example":            "",
	} {
		if got := olsContextVhost(in); got != want {
			t.Errorf("olsContextVhost(%q) = %q, want %q", in, got, want)
		}
	}
}

// A render that rewrites every vhost (once after an upgrade changes the
// rendered form) still does not let a tenant who moved its own folder away
// reject another account's change: the store names that vhost, and the test
// excuses OpenLiteSpeed's missing-document-root warning for exactly its
// document root. Its errors and every other warning still fail the change.
// The change's own vhost is always judged in full.
func TestJudgedVhostsExcuseOnlyABrokenTenantsDocRoot(t *testing.T) {
	mine, other, broken := olsweb.NamePrefix+"uaaaa", olsweb.NamePrefix+"ubbbb", olsweb.NamePrefix+"ucccc"
	sites := []olsweb.Site{
		{Name: "uaaaa", DocRoot: "/home/mineacct/public_html"},
		{Name: "ubbbb", DocRoot: "/home/otheracct/public_html"},
		{Name: "ucccc", DocRoot: "/home/brk55596/public_html"},
	}
	everything := map[string]bool{mine: true, other: true, broken: true}
	strict, gone := judgedVhosts(everything, "", map[string]bool{broken: true}, sites)
	if len(strict) != 2 || !strict[mine] || !strict[other] || strict[broken] || len(gone) != 1 || gone[broken] != "/home/brk55596/public_html/" {
		t.Fatalf("strict %v, docroot gone %v", strict, gone)
	}
	if strict, gone := judgedVhosts(map[string]bool{mine: false, other: true}, mine, nil, sites); len(strict) != 2 || !strict[mine] || !strict[other] || len(gone) != 0 {
		t.Fatalf("a touched certificate is judged, an unwritten vhost is not: %v %v", strict, gone)
	}
	if strict, gone := judgedVhosts(everything, broken, map[string]bool{broken: true}, sites); !strict[broken] || len(gone) != 0 {
		t.Fatalf("the change's own site is judged in full: %v %v", strict, gone)
	}
	if strict, gone := judgedVhosts(everything, "", map[string]bool{broken: true}, sites[:2]); !strict[broken] || len(gone) != 0 {
		t.Fatalf("a broken vhost with no site to name its document root is judged in full: %v %v", strict, gone)
	}

	// The messages OpenLiteSpeed 1.9.4 printed on the dev VM after a tenant
	// moved public_html away (broker-web proof, section 6; time and process
	// ID are placeholders).
	line := func(level, context, text string) string {
		if context != "" {
			context = "[config:server:vhosts:vhost:" + context + "] "
		}
		return "2026-11-23 00:00:00.000000 [" + level + "] [1] " + context + text + "\n"
	}
	stock := line("WARN", "Example", "Uid of /usr/local/lsws/Example/html/ is 0, smaller than minimum requirement 11, use server uid!")
	failed := line("WARN", broken, "configuration failed!")
	missing := line("WARN", "", "Path for document root is not accessible: /home/brk55596/public_html/")
	cases := []struct {
		name string
		out  string
		code int
		ok   bool
	}{
		{"its document root is missing", stock + failed + missing, 1, true},
		{"the same lines in the other order", missing + stock + failed, 1, true},
		{"another account's document root is missing", failed + line("WARN", "", "Path for document root is not accessible: /home/otheracct/public_html/"), 1, false},
		{"configuration failed for another reason", failed, 1, false},
		{"another warning in its context", line("WARN", broken, "Path for vhost root is invalid: /home/brk55596/"), 1, false},
		{"an error in its context", line("ERROR", broken, "Path is in the access denied list:/etc/") + failed + missing, 2, false},
		{"its rendered certificate fails", line("ERROR", broken, "[SSL] Config SSL Context: failed to load certificate file") + failed + missing, 2, false},
		{"the missing-document-root text as an error", failed + line("ERROR", "", "Path for document root is not accessible: /home/brk55596/public_html/"), 2, false},
		{"a rewritten healthy vhost's warning", failed + missing + line("WARN", other, "path /home/otheracct/public_html/ does not exist"), 1, false},
	}
	for _, c := range cases {
		if got := olsTestPasses([]byte(c.out), c.code, strict, gone, nil); got != c.ok {
			t.Errorf("%s: passes %v, want %v", c.name, got, c.ok)
		}
	}
	// Judged as rewritten in full, or without the store naming it, the
	// missing document root fails the change.
	ok := stock + failed + missing
	if olsTestPasses([]byte(ok), 1, everything, nil, nil) {
		t.Fatal("judged in full, the broken tenant's vhost passed")
	}
	if strict, gone := judgedVhosts(everything, "", nil, sites); olsTestPasses([]byte(ok), 1, strict, gone, nil) {
		t.Fatal("without the store naming it, the broken vhost passed")
	}
}

// A tenant can remove a PHP folder after the broker found it and before
// `openlitespeed -t` reads the config. OpenLiteSpeed 1.9.5 then prints one
// [ERROR] for that folder's context (the per-folder PHP research and the
// broker's PHP-folder proof; time and process ID are placeholders). That
// line, and only that line, does not decide the change.
func TestOLSTestExcusesOnlyAPHPFolderGoneSinceTheCheck(t *testing.T) {
	mine, other, paused := olsweb.NamePrefix+"uaaaa", olsweb.NamePrefix+"ubbbb", olsweb.NamePrefix+"ucccc"
	settings := []olsweb.PHPSetting{{Name: "memory_limit", Value: "256M"}}
	sites := []olsweb.Site{
		{Name: "uaaaa", DocRoot: "/home/mineacct/public_html", PHPFolders: []olsweb.PHPFolder{{Path: "/blog/", Settings: settings}, {Path: "/blog/wp-admin/", Settings: settings}}},
		{Name: "ubbbb", DocRoot: "/home/otheracct/public_html", PHPFolders: []olsweb.PHPFolder{{Path: "/shop/", Settings: settings}}},
		{Name: "ucccc", DocRoot: "/home/pausedacct/public_html", Suspended: true, PHPFolders: []olsweb.PHPFolder{{Path: "/old/", Settings: settings}}},
	}
	// Every vhost judged in full: the change's own site, or a render that
	// rewrote them all.
	strict := map[string]bool{mine: true, other: true, paused: true}
	folderGone := phpFolderGoneLines(sites)
	if len(folderGone) != 3 {
		t.Fatalf("lines for an active site's PHP folders only: %v", folderGone)
	}
	line := func(level, context, text string) string {
		if context != "" {
			context = "[config:server:vhosts:vhost:" + context + "] "
		}
		return "2026-12-08 19:41:35.445569 [" + level + "] [1] " + context + text + "\n"
	}
	gone := func(vhost, path, docRoot string) string {
		return line("ERROR", vhost+":context:"+path, "path is not accessible: "+docRoot+path)
	}
	stock := line("WARN", "Example", "Uid of /usr/local/lsws/Example/html/ is 0, smaller than minimum requirement 11, use server uid!")
	blog := gone(mine, "/blog/", "/home/mineacct/public_html")
	cases := []struct {
		name string
		out  string
		code int
		ok   bool
	}{
		{"a PHP folder gone since the check", blog, 2, true},
		{"beside the stock warning", stock + blog, 2, true},
		{"two PHP folders gone", blog + gone(mine, "/blog/wp-admin/", "/home/mineacct/public_html"), 2, true},
		{"two vhosts' PHP folders gone", blog + gone(other, "/shop/", "/home/otheracct/public_html"), 2, true},
		{"a path that is not one of its PHP folders", gone(mine, "/cart/", "/home/mineacct/public_html"), 2, false},
		{"another vhost's PHP folder", gone(mine, "/shop/", "/home/mineacct/public_html"), 2, false},
		{"another vhost's PHP folder under its document root", gone(mine, "/shop/", "/home/otheracct/public_html"), 2, false},
		{"another document root", gone(mine, "/blog/", "/home/otheracct/public_html"), 2, false},
		{"a suspended site's folder", gone(paused, "/old/", "/home/pausedacct/public_html"), 2, false},
		{"as a warning", line("WARN", mine+":context:/blog/", "path is not accessible: /home/mineacct/public_html/blog/"), 1, false},
		{"another warning in the folder's context", line("WARN", mine+":context:/blog/", "path is too long: /home/mineacct/public_html/blog/"), 1, false},
		{"another error in the folder's context", line("ERROR", mine+":context:/blog/", "path is too long: /home/mineacct/public_html/blog/"), 2, false},
		{"in the vhost's own context", line("ERROR", mine, "path is not accessible: /home/mineacct/public_html/blog/"), 2, false},
		{"without a context", line("ERROR", "", "path is not accessible: /home/mineacct/public_html/blog/"), 2, false},
		{"a vhost that is not the broker's", gone("Example", "/blog/", "/home/mineacct/public_html"), 2, false},
		{"another error alongside", blog + line("ERROR", mine, "something else is wrong"), 2, false},
		{"a server error alongside", blog + line("ERROR", "", "bad config"), 2, false},
		{"a warning of the vhost alongside", blog + line("WARN", mine, "something else is wrong"), 2, false},
		{"an exit status the lines do not explain", blog, 3, false},
	}
	for _, c := range cases {
		if got := olsTestPasses([]byte(c.out), c.code, strict, nil, folderGone); got != c.ok {
			t.Errorf("%s: passes %v, want %v", c.name, got, c.ok)
		}
	}
	// Without the rendered folders, the line fails the change as before.
	if olsTestPasses([]byte(blog), 2, strict, nil, nil) {
		t.Fatal("the line passed without the folders the vhost was rendered with")
	}
	// After the broker's check left a folder out, its line fails again.
	kept := slices.Clone(sites)
	kept[0].PHPFolders = kept[0].PHPFolders[1:]
	if olsTestPasses([]byte(blog), 2, strict, nil, phpFolderGoneLines(kept)) {
		t.Fatal("the line passed for a folder the vhost was not rendered with")
	}
}

// The web server's access is written through handles that match the
// identities recorded at create, so a tenant who swaps public_html gets a
// refusal, not an ACL on whatever the swap points at.
func TestRootOnlyWebAccessFollowsNoLink(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: writes ACLs on directories another user owns")
	}
	base, e := os.MkdirTemp("/etc", "sifruno-test-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	const uid, gid, webUID = 54322, 54322, 65534
	homes, target := filepath.Join(base, "homes"), filepath.Join(base, "target")
	home := filepath.Join(homes, "webacct")
	public := filepath.Join(home, "public_html")
	tenantDir := func(p string) {
		t.Helper()
		if os.Mkdir(p, 0750) != nil || os.Chown(p, uid, gid) != nil || os.Chmod(p, 0750) != nil {
			t.Fatalf("fixture %s", p)
		}
	}
	if os.Chmod(base, 0755) != nil || os.Mkdir(homes, 0755) != nil || os.Chmod(homes, 0755) != nil || os.Mkdir(target, 0750) != nil {
		t.Fatal("fixture")
	}
	tenantDir(home)
	tenantDir(public)
	homeID, e1 := dirIdentity(home, uid, gid, 0750)
	publicID, e2 := dirIdentity(public, uid, gid, 0750)
	if e1 != nil || e2 != nil {
		t.Fatal("fixture identity")
	}
	n := &linuxSystem{opts: BrokerOptions{HomesDir: homes}, webUID: webUID}
	r := record{Account: Account{ID: strings.Repeat("c", 32), Username: "webacct", UID: uid, GID: gid}, Ownership: ownership{Home: homeID, Public: publicID}}
	acl := func(p string) []byte {
		buf := make([]byte, 256)
		size, e := unix.Getxattr(p, aclXattr, buf)
		if e != nil {
			return nil
		}
		return buf[:size]
	}

	if e := n.GrantWebAccess(t.Context(), r); e != nil {
		t.Fatalf("grant on the recorded directories: %v", e)
	}
	if !bytes.Equal(acl(home), webACL(webUID, 1)) || !bytes.Equal(acl(public), webACL(webUID, 5)) {
		t.Fatal("the grant did not write the expected ACLs")
	}
	for _, p := range []string{home, public} {
		if info, e := os.Stat(p); e != nil || info.Mode().Perm() != 0750 {
			t.Fatalf("%s lost mode 0750", p)
		}
	}

	// The web server's user changed (OpenLiteSpeed's workerUser): the new
	// user takes the old one's place, so the old one reads nothing more. The
	// disk has another number since the folders were recorded.
	r.Ownership = otherNumbers(r.Ownership)
	changed := &linuxSystem{opts: n.opts, webUID: 54323}
	if e := changed.GrantWebAccess(t.Context(), r); e != nil {
		t.Fatalf("grant for another web user: %v", e)
	}
	if !bytes.Equal(acl(home), webACL(54323, 1)) || !bytes.Equal(acl(public), webACL(54323, 5)) {
		t.Fatal("the new web user did not take the old one's place")
	}

	// The tenant moves public_html away and puts a link to a root directory
	// in its place.
	if os.Rename(public, filepath.Join(home, "public_old")) != nil || os.Symlink(target, public) != nil {
		t.Fatal("swap")
	}
	if e := n.GrantWebAccess(t.Context(), r); e == nil {
		t.Fatal("the grant followed a symlinked public_html")
	}
	if acl(target) != nil {
		t.Fatal("the link's target gained an ACL")
	}

	// A different directory under the same name is refused too.
	if os.Remove(public) != nil {
		t.Fatal("unswap")
	}
	tenantDir(public)
	if e := n.GrantWebAccess(t.Context(), r); e == nil {
		t.Fatal("the grant accepted a directory other than the recorded public_html")
	}
	if acl(public) != nil {
		t.Fatal("the replacement directory gained an ACL")
	}
}

// TestOLSOutputOnThisHost judges a saved `openlitespeed -t` run with the
// broker's own rule. The dev VM proof runs it on real output; elsewhere it
// skips.
func TestOLSOutputOnThisHost(t *testing.T) {
	path := os.Getenv("SIFRUNO_OLS_TEST_OUTPUT")
	if path == "" {
		t.Skip("set SIFRUNO_OLS_TEST_OUTPUT, _CODE, _CHANGED and _WANT (and _DOCROOT_GONE or _PHP_FOLDERS) to judge a saved openlitespeed -t run")
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	code, err := strconv.Atoi(os.Getenv("SIFRUNO_OLS_TEST_CODE"))
	if err != nil {
		t.Fatal(err)
	}
	changed := map[string]bool{}
	if vhost := os.Getenv("SIFRUNO_OLS_TEST_CHANGED"); vhost != "" {
		changed[vhost] = true
	}
	// _DOCROOT_GONE is VHOST=PATH: a rewritten vhost of another account
	// whose tenant moved its folder, and the document root its config names.
	docRootGone := map[string]string{}
	if v := os.Getenv("SIFRUNO_OLS_TEST_DOCROOT_GONE"); v != "" {
		vhost, path, ok := strings.Cut(v, "=")
		if !ok {
			t.Fatalf("SIFRUNO_OLS_TEST_DOCROOT_GONE=%q is not VHOST=PATH", v)
		}
		docRootGone[vhost] = path
	}
	// _PHP_FOLDERS is VHOST=DOCROOT=PATH,PATH...: the PHP folders a broker
	// vhost was rendered with, and its document root as rendered.
	var sites []olsweb.Site
	if v := os.Getenv("SIFRUNO_OLS_TEST_PHP_FOLDERS"); v != "" {
		parts := strings.SplitN(v, "=", 3)
		if len(parts) != 3 || !strings.HasPrefix(parts[0], olsweb.NamePrefix) {
			t.Fatalf("SIFRUNO_OLS_TEST_PHP_FOLDERS=%q is not VHOST=DOCROOT=PATH,PATH...", v)
		}
		site := olsweb.Site{Name: strings.TrimPrefix(parts[0], olsweb.NamePrefix), DocRoot: parts[1]}
		for _, path := range strings.Split(parts[2], ",") {
			site.PHPFolders = append(site.PHPFolders, olsweb.PHPFolder{Path: path})
		}
		sites = append(sites, site)
	}
	want := os.Getenv("SIFRUNO_OLS_TEST_WANT") == "pass"
	if got := olsTestPasses(out, code, changed, docRootGone, phpFolderGoneLines(sites)); got != want {
		t.Fatalf("exit %d, rewritten vhosts %v, document roots gone %v, PHP folders %+v: passes %v, want %v", code, changed, docRootGone, sites, got, want)
	}
}

// The broker makes the ACME challenge directory for the panel's user when it
// is missing, accepts it as it is when safe, and refuses one others can write.
func TestRootOnlyChallengeDir(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: makes a directory owned by another user")
	}
	base, e := os.MkdirTemp("/etc", "sifruno-test-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if os.Chmod(base, 0755) != nil {
		t.Fatal("fixture")
	}
	const controller = 54323
	n := &linuxSystem{opts: BrokerOptions{ControllerUID: controller}}
	users := []nativeUser{{Username: "panel", UID: controller, GID: controller}}
	dir := filepath.Join(base, "acme")
	if e := n.ensureChallengeDir(dir, users); e != nil {
		t.Fatalf("make: %v", e)
	}
	info, e := os.Lstat(dir)
	st, _ := info.Sys().(*syscall.Stat_t)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0755 || st == nil || st.Uid != controller || st.Gid != controller {
		t.Fatalf("made %v", info)
	}
	if e := n.ensureChallengeDir(dir, users); e != nil {
		t.Fatalf("existing: %v", e)
	}
	if os.Chmod(dir, 0777) != nil {
		t.Fatal("chmod")
	}
	if n.ensureChallengeDir(dir, users) == nil {
		t.Fatal("a directory anyone can write was accepted")
	}
	if n.ensureChallengeDir(dir, nil) == nil {
		t.Fatal("a missing controller user was accepted")
	}
}

// A site's cache store goes with everything in it, and a link inside it,
// or in the store's own place, is removed itself: what it points at stays.
// A store that is not there is no error.
func TestRemoveTreeAtFollowsNoLink(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	cache := filepath.Join(base, "cachedata")
	for _, d := range []string{outside, filepath.Join(outside, "keep"), filepath.Join(cache, "sifruno-uone", "priv", "a", "b"), filepath.Join(cache, "sifruno-uone", "c")} {
		if os.MkdirAll(d, 0755) != nil {
			t.Fatal("fixture")
		}
	}
	for _, f := range []string{filepath.Join(outside, "keep", "file"), filepath.Join(cache, "sifruno-uone", "priv", "a", "b", "page"), filepath.Join(cache, "sifruno-uone", "c", "page")} {
		if os.WriteFile(f, []byte("x"), 0644) != nil {
			t.Fatal("fixture")
		}
	}
	for link, target := range map[string]string{
		filepath.Join(cache, "sifruno-uone", "priv", "dir-link"):  filepath.Join(outside, "keep"),
		filepath.Join(cache, "sifruno-uone", "c", "file-link"):    filepath.Join(outside, "keep", "file"),
		filepath.Join(cache, "sifruno-utwo"):                      outside,
		filepath.Join(cache, "sifruno-uone", "priv", "a", "loop"): ".",
	} {
		if os.Symlink(target, link) != nil {
			t.Fatal("fixture")
		}
	}
	root, e := openRootDir(cache)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	for _, name := range []string{"sifruno-uone", "sifruno-utwo", "sifruno-uthree"} {
		if e := removeTreeAt(ctx, int(root.Fd()), name, 0); e != nil {
			t.Fatalf("remove %s: %v", name, e)
		}
		if _, e := os.Lstat(filepath.Join(cache, name)); !os.IsNotExist(e) {
			t.Fatalf("%s is still there: %v", name, e)
		}
	}
	if b, e := os.ReadFile(filepath.Join(outside, "keep", "file")); e != nil || string(b) != "x" {
		t.Fatalf("a file a link pointed at went too: %v", e)
	}
	for _, bad := range []string{"", ".", "..", "a/b"} {
		if removeTreeAt(ctx, int(root.Fd()), bad, 0) == nil {
			t.Fatalf("name %q accepted", bad)
		}
	}
	deep := filepath.Join(cache, "deep")
	if os.MkdirAll(filepath.Join(deep, strings.Repeat("d/", maxTreeDepth+1)), 0755) != nil {
		t.Fatal("fixture")
	}
	if removeTreeAt(ctx, int(root.Fd()), "deep", 0) == nil {
		t.Fatal("a tree deeper than the bound was removed")
	}
}

// A site's cache store loses its pages, also those being written, and keeps
// its folders and the running server's own files. A link in it goes itself,
// and one in the store's own place is refused: what they point at stays.
func TestEmptyStoreAtKeepsTheStore(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	cache := filepath.Join(base, "cachedata")
	hash := filepath.Join(cache, "sifruno-uone", "w994", "7", "9", "b")
	private := filepath.Join(cache, "sifruno-uone", "w994", "priv", "a")
	for _, d := range []string{outside, hash, private} {
		if os.MkdirAll(d, 0755) != nil {
			t.Fatal("fixture")
		}
	}
	pages := []string{filepath.Join(hash, "79b5e5c52e57e58a"), filepath.Join(hash, "79b5e5c52e57e58b.S"), filepath.Join(hash, "79b5e5c52e57e58c.tmp"), filepath.Join(private, "79b5e5c52e57e58d")}
	kept := []string{filepath.Join(cache, "sifruno-uone", "w994", ".cacheman.shm"), filepath.Join(cache, "sifruno-uone", "w994", ".cacheman.lock"), filepath.Join(outside, "file")}
	for _, f := range append(slices.Clone(pages), kept...) {
		if os.WriteFile(f, []byte("x"), 0644) != nil {
			t.Fatal("fixture")
		}
	}
	links := map[string]string{filepath.Join(hash, "dir-link"): outside, filepath.Join(hash, "file-link"): filepath.Join(outside, "file")}
	for link, target := range links {
		if os.Symlink(target, link) != nil {
			t.Fatal("fixture")
		}
		pages = append(pages, link)
	}
	if os.Symlink(outside, filepath.Join(cache, "sifruno-utwo")) != nil {
		t.Fatal("fixture")
	}
	root, e := openRootDir(cache)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	for _, name := range []string{"sifruno-uone", "sifruno-uthree"} {
		if e := emptyStoreAt(ctx, int(root.Fd()), name, 0); e != nil {
			t.Fatalf("empty %s: %v", name, e)
		}
	}
	for _, page := range pages {
		if _, e := os.Lstat(page); !os.IsNotExist(e) {
			t.Fatalf("%s is still there: %v", page, e)
		}
	}
	for _, name := range append(kept, hash, private) {
		if _, e := os.Lstat(name); e != nil {
			t.Fatalf("%s went too: %v", name, e)
		}
	}
	for _, bad := range []string{"", ".", "..", "a/b", "sifruno-utwo"} {
		if emptyStoreAt(ctx, int(root.Fd()), bad, 0) == nil {
			t.Fatalf("name %q accepted", bad)
		}
	}
	if _, e := os.Lstat(kept[2]); e != nil {
		t.Fatalf("a file behind a link went: %v", e)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if emptyStoreAt(gone, int(root.Fd()), "sifruno-uone", 0) == nil {
		t.Fatal("it went on after its time was up")
	}
}

// The broker makes the suspended sites' directory, root's and empty, when it
// is missing, accepts it as it is, and refuses one that holds anything or
// that others can write.
func TestRootOnlySuspendedDir(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: makes a root-owned directory under a root-owned parent")
	}
	base, e := os.MkdirTemp("/etc", "sifruno-test-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if os.Chmod(base, 0755) != nil {
		t.Fatal("fixture")
	}
	dir := filepath.Join(base, "suspended")
	if e := ensureEmptyRootDir(dir); e != nil {
		t.Fatalf("make: %v", e)
	}
	info, e := os.Lstat(dir)
	st, _ := info.Sys().(*syscall.Stat_t)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0755 || st == nil || st.Uid != 0 || st.Gid != 0 {
		t.Fatalf("made %v", info)
	}
	if e := ensureEmptyRootDir(dir); e != nil {
		t.Fatalf("existing: %v", e)
	}
	if os.WriteFile(filepath.Join(dir, "index.html"), []byte("planted"), 0644) != nil {
		t.Fatal("plant")
	}
	if ensureEmptyRootDir(dir) == nil {
		t.Fatal("a directory that holds a file was accepted")
	}
	if os.Remove(filepath.Join(dir, "index.html")) != nil || os.Chmod(dir, 0777) != nil {
		t.Fatal("chmod")
	}
	if ensureEmptyRootDir(dir) == nil {
		t.Fatal("a directory anyone can write was accepted")
	}
}

// A site's realm files follow the web server's user as its folders do, and
// nothing but root's own regular files is touched.
func TestRootOnlyRealmFilesFollowTheWebUser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: writes ACLs that name other users")
	}
	base := t.TempDir()
	root, e := openRootDir(base)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	const site, was, now = "u" + "0123456789abcdef0123456789abcde", 65534, 54323
	if e := grantRealms(root, site, now); e != nil {
		t.Fatalf("a site without realm files: %v", e)
	}
	path := filepath.Join(base, site)
	if os.Mkdir(path, 0750) != nil || os.Chmod(path, 0750) != nil {
		t.Fatal("fixture")
	}
	dir, e := openDirectoryAt(int(root.Fd()), site)
	if e != nil {
		t.Fatal(e)
	}
	defer dir.Close()
	const name = "realm1.htpasswd"
	if e := writeRealmFile(dir, name, []byte("user:hash\n"), was); e != nil {
		t.Fatal(e)
	}
	acl := func(p string) []byte {
		buf := make([]byte, 256)
		size, e := unix.Getxattr(p, aclXattr, buf)
		if e != nil {
			return nil
		}
		return buf[:size]
	}
	file := filepath.Join(path, name)
	if !bytes.Equal(acl(file), realmFileACL(was)) {
		t.Fatal("fixture: the file's ACL")
	}
	if e := grantRealms(root, site, now); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(acl(file), realmFileACL(now)) || !bytes.Equal(acl(path), webACL(now, 5)) {
		t.Fatal("the realm files did not follow the web server's user")
	}
	// The same bytes written again for another user get that user's entry.
	if e := writeRealmFile(dir, name, []byte("user:hash\n"), was); e != nil || !bytes.Equal(acl(file), realmFileACL(was)) {
		t.Fatalf("an unchanged file kept the other user's entry: %v", e)
	}
	target := filepath.Join(base, "target")
	if os.WriteFile(target, []byte("x"), 0600) != nil || os.Symlink(target, filepath.Join(path, "realm2.htpasswd")) != nil {
		t.Fatal("fixture")
	}
	if e := grantRealms(root, site, now); e == nil || acl(target) != nil {
		t.Fatal("a link in the site's directory was followed")
	}
}

// The user files of a person's protected folders stand in the same directory
// as a move's, each side leaving the other's alone, and one that no set names
// goes, a half written one too.
func TestOwnRealmFilesKeepToThemselves(t *testing.T) {
	base := t.TempDir()
	root, e := os.Open(base)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	const site = "u" + "0123456789abcdef0123456789abcde"
	if e := keepOwnRealms(context.Background(), root, site, nil); e != nil {
		t.Fatalf("a site without user files: %v", e)
	}
	path := filepath.Join(base, site)
	if os.Mkdir(path, 0750) != nil {
		t.Fatal("fixture")
	}
	name := func(folder string) string {
		return filepath.Base(olsweb.OwnRealmFile(site, folder, []byte("user:hash\n")))
	}
	kept, old := name("/members/"), name("/old/")
	for _, file := range []string{"realm1.htpasswd", kept, old, old + ".tmp-1"} {
		if os.WriteFile(filepath.Join(path, file), []byte("user:hash\n"), 0600) != nil {
			t.Fatal("fixture")
		}
	}
	if e := keepOwnRealms(context.Background(), root, site, map[string][]byte{kept: nil}); e != nil {
		t.Fatal(e)
	}
	left := func() []string {
		names, _ := filepath.Glob(filepath.Join(path, "*"))
		for i := range names {
			names[i] = filepath.Base(names[i])
		}
		return names
	}
	if got := left(); !slices.Equal(got, []string{kept, "realm1.htpasswd"}) {
		t.Fatalf("left %v", got)
	}
	if e := keepOwnRealms(context.Background(), root, site, nil); e != nil || !slices.Equal(left(), []string{"realm1.htpasswd"}) {
		t.Fatalf("left %v, %v", left(), e)
	}
	if os.Remove(filepath.Join(path, "realm1.htpasswd")) != nil || keepOwnRealms(context.Background(), root, site, nil) != nil {
		t.Fatal("an empty directory")
	}
	if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
		t.Fatalf("an empty directory stays: %v", e)
	}
}
