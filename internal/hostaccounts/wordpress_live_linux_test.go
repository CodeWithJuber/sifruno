//go:build linux

package hostaccounts

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// liveBench is a copyBench whose second website is the finished test copy of
// the first, which has gone on since. find, cp and chmod run for real too; the
// backup storage has one backup, of the live website as it is.
type liveBench struct {
	*copyBench
	live, copied Account
	// asked and state are what each website's WordPress says, by username.
	asked, state map[string]map[string]any
	// after is laid over the live website's state once options were set or its
	// files came.
	after map[string]any
	sets  []wordPressLiveKept
	was   map[string]string
	// orders is the live website's database now, as a dump of it says it.
	orders string
	// breaks, when it answers true, fails that program.
	breaks func(r record, path string, args []string) bool
}

const (
	liveBackup = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	copyConfig = `<?php
define( 'DB_NAME', 'testacct_wp' );
define( 'DB_USER', 'testacct_wp' );
define( 'DB_PASSWORD', 'the-copy-password' );
define( 'DB_HOST', '127.0.0.1' );
define( 'DISABLE_WP_CRON', true );
define( 'WP_HOME', 'https://test.fixture.test' );
$table_prefix = 'wp_';
require_once ABSPATH . 'wp-settings.php';
`
)

func putTree(t *testing.T, public string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(public, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// tree is every file of a folder with its text.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		body, err := os.ReadFile(path)
		out[strings.TrimPrefix(path, root+"/")] = string(body)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func newLiveBench(t *testing.T) *liveBench {
	t.Helper()
	b := &liveBench{copyBench: newCopyBench(t)}
	b.live, b.copied = b.from, b.to
	b.f.tools().quota = map[int]quotaUsage{b.live.UID: {UsedKiB: 10 << 10}}
	if err := os.Remove(filepath.Join(b.live.PublicHTML, "link")); err != nil {
		t.Fatal(err)
	}
	putTree(t, b.live.PublicHTML, map[string]string{
		"wp-load.php": "<?php // load", "wp-blog-header.php": "<?php // header", "wordfence-waf.php": "<?php include '" + b.live.Home + "/public_html/wp-content/plugins/wordfence/waf/bootstrap.php';",
		"wp-content/plugins/old/old.php": "<?php // deleted on the copy", "wp-content/plugins/shop/shop.php": "<?php // version 1", "wp-content/uploads/2026/new.jpg": "a picture since the copy",
		"wp-content/wflogs/config.php": "the live firewall", ".well-known/brand.txt": "the live domain's", "wp-admin/index.php": "<?php // admin",
	})
	putTree(t, b.copied.PublicHTML, map[string]string{
		"index.php": "<?php // the shop, new", "wp-load.php": "<?php // load", "wp-blog-header.php": "<?php // header", "wp-admin/index.php": "<?php // admin, new", "wp-config.php": copyConfig, "wp-config.php.bak": copyConfig,
		"wp-content/plugins/shop/shop.php": "<?php // version 2", "wp-content/uploads/2026/shirt.jpg": "a better picture", "wp-content/uploads/2026/copy.jpg": "a picture of the copy",
		"wp-content/mu-plugins/sifruno-test-copy.php": string(wordPressCopyMail), "wp-content/mu-plugins/own.php": "<?php // its own", "wp-content/cache/page.html": "a page of the copy",
		"wp-content/wflogs/config.php": "the copy's firewall", ".well-known/brand.txt": "the copy's domain's", "wordfence-waf.php": "<?php include '" + b.copied.Home + "/public_html/wp-content/plugins/wordfence/waf/bootstrap.php';",
		".user.ini": "auto_prepend_file = '" + b.copied.Home + "/public_html/wordfence-waf.php'\n",
		".htaccess": "# new\nRewriteCond %{HTTP_HOST} !^test\\.fixture\\.test$\nRewriteRule (.*) https://test.fixture.test/$1 [R=301,L]\n",
	})
	b.asked = map[string]map[string]any{
		"fixtureacct": {"version": "6.9.1", "inside": true, "db_name": "fixtureacct_wp", "db_host": "127.0.0.1", "addresses": []string{"https://www.fixture.test", "http://fixture.test"}},
		"testacct":    {"version": "6.9.2", "inside": true, "db_name": "testacct_wp", "db_host": "127.0.0.1", "addresses": []string{"https://test.fixture.test", "https://test.fixture.test"}},
	}
	b.state = map[string]map[string]any{
		"fixtureacct": {"version": "6.9.1", "db_name": "fixtureacct_wp", "prefix": "wp_", "kept": map[string]string{"home": "https://www.fixture.test", "siteurl": "https://www.fixture.test", "blog_public": "1"}, "timed": true, "held": false,
			"uploads": b.live.PublicHTML + "/wp-content/uploads", "db_code": 60717, "db_version": 60717, "addresses": []string{"https://www.fixture.test", "https://www.fixture.test"}},
		"testacct": {"version": "6.9.2", "db_name": "testacct_wp", "prefix": "wp_", "kept": map[string]string{"home": "https://test.fixture.test", "siteurl": "https://test.fixture.test", "blog_public": "0"}, "timed": false, "held": true,
			"uploads": b.copied.PublicHTML + "/wp-content/uploads", "db_code": 60717, "db_version": 60717, "addresses": []string{"https://test.fixture.test", "https://test.fixture.test"}},
	}
	e := b.s.backup.(*resticEngine)
	e.run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		if b.before != nil {
			b.before(record{Account: Account{UID: c.uid}}, c.path, c.args)
		}
		if b.breaks != nil && b.breaks(record{Account: Account{UID: c.uid}}, c.path, c.args) {
			return []byte("it did not work"), 2, nil
		}
		if slices.Contains([]string{tarPath, duPath, lsPath, findPath}, c.path) {
			if c.uid == 0 || c.memory == 0 {
				t.Errorf("%s runs as root or without a bound", c.path)
			}
			b.tools.mu.Lock()
			b.tools.ran = append(b.tools.ran, ranCommand{path: c.path, args: c.args, uid: c.uid})
			b.tools.mu.Unlock()
			c.uid, c.gid = 0, 0
			return runBackupCommand(ctx, c)
		}
		if c.path == mariadbDumpPath && c.uid == b.live.UID {
			b.tools.mu.Lock()
			b.tools.ran = append(b.tools.ran, ranCommand{path: c.path, args: c.args, uid: c.uid})
			b.tools.mu.Unlock()
			io.WriteString(c.stdout, b.orders)
			return nil, 0, nil
		}
		return b.tools.run(ctx, c)
	}
	b.orders = "CREATE TABLE `wp_posts` (`ID` bigint); -- the live orders\n"
	b.s.wordPressLiveSettle = time.Millisecond
	b.tools.realCopy = true
	b.tools.answers["SELECT IF(TABLE_TYPE"] = "table\t" + hex.EncodeToString([]byte("wp_posts")) + "\nview\t" + hex.EncodeToString([]byte("odd`name")) + "\n"
	b.s.wordPressCopies.(*siteCopier).cli = b.cli
	b.backUp(t, time.Now())
	if _, _, err := e.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := b.s.writeBackup("target", storedTarget{Target: engineTarget(t), PasswordSaved: true, Actor: "test operator", Reason: "Fixture", UpdatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return b
}

// backUp makes the storage's one backup, of the live website as it is now.
func (b *liveBench) backUp(t *testing.T, at time.Time) {
	t.Helper()
	b.was = tree(t, b.live.PublicHTML)
	b.tools.restored = map[string]string{"fixtureacct_wp.sql": "CREATE TABLE `wp_posts` (`ID` bigint); -- the backup\n", "notes.txt": "a file of the home", "mail/new": "another"}
	for name, body := range b.was {
		b.tools.restored["public_html/"+name] = body
	}
	raw, _ := json.Marshal([]map[string]any{{"id": liveBackup, "time": at.UTC().Format(time.RFC3339), "hostname": backupHost,
		"tags": []string{"sifruno", accountTag(b.live.ID), databaseTag("fixtureacct_wp")}, "paths": []string{b.live.Home, dumpDir(b.s.backup.(*resticEngine).dir, b.live.ID)}}})
	b.tools.snapshots = string(raw)
}

var setText = regexp.MustCompile(`base64_decode\('([^']+)'\)`)

func (b *liveBench) cli(ctx context.Context, r record, stdout, stderr io.Writer, args ...string) (int, error) {
	if _, bounded := ctx.Deadline(); !bounded {
		return -1, ErrUnavailable
	}
	if b.before != nil {
		b.before(r, "wp", args)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.runs = append(b.runs, append([]string{r.Account.Username}, args...))
	if b.breaks != nil && b.breaks(r, "wp", args) {
		io.WriteString(stderr, "Error: it did not work\n")
		return 1, nil
	}
	text := strings.Join(args, " ")
	says := b.asked[r.Account.Username]
	switch {
	case slices.Contains(args, "search-replace"):
		io.WriteString(stdout, "3\n")
		return 0, nil
	case strings.Contains(text, "'kept' =>"):
		says = maps.Clone(b.state[r.Account.Username])
		filled, _ := os.ReadFile(filepath.Join(r.Account.PublicHTML, "wp-config.php"))
		if set := setText.FindStringSubmatch(text); set != nil {
			raw, _ := base64.StdEncoding.DecodeString(set[1])
			var kept wordPressLiveKept
			if err := json.Unmarshal(raw, &kept); err != nil {
				return -1, err
			}
			b.sets = append(b.sets, kept)
		}
		if r.Account.ID == b.live.ID && strings.Contains(string(filled), "503") {
			maps.Copy(says, b.after)
		}
	}
	line, _ := json.Marshal(says)
	io.WriteString(stdout, "\nsifruno-copy:"+string(line)+"\n")
	return 0, nil
}

func (b *liveBench) input() WordPressLiveInput {
	return WordPressLiveInput{ExpectedRevision: b.live.Revision, Source: b.copied.ID, SourceRevision: b.copied.Revision, Backup: liveBackup, Reason: "Put live"}
}

func (b *liveBench) undoInput() WordPressLiveUndoInput {
	return WordPressLiveUndoInput{ExpectedRevision: b.live.Revision, Backup: liveBackup, Seen: UndoSawOpen, Reason: "Go back"}
}

func (b *liveBench) closed(t *testing.T) bool {
	t.Helper()
	config, err := os.ReadFile(filepath.Join(b.live.PublicHTML, "wp-config.php"))
	return err == nil && strings.Contains(string(config), "http_response_code( 503 )")
}

// loads is what was put into the live website's database, in turn.
func (b *liveBench) loads() []string {
	b.tools.mu.Lock()
	defer b.tools.mu.Unlock()
	var out []string
	for _, c := range b.tools.ran {
		if c.path == mariadbPath && c.uid == b.live.UID {
			out = append(out, c.stdin)
		}
	}
	return out
}

// wayBack: the live website's database is kept on the server.
func (b *liveBench) wayBack() bool {
	return len(b.s.wordPressCopies.WaysBack()) != 0
}

// state is what the helper says of the last time.
func (b *liveBench) liveState(t *testing.T, keep bool) WordPressLiveState {
	t.Helper()
	got, err := b.s.wordPressLiveState(context.Background(), b.live.ID, WordPressLiveStateInput{Backup: liveBackup, Keep: keep}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// idle: nothing of root's is left, and neither website is held.
func (b *liveBench) idle(t *testing.T) {
	t.Helper()
	left, err := b.s.leftovers()
	if err != nil || len(left) != 0 || len(b.s.installing) != 0 {
		t.Errorf("leftovers %v %v, busy %v", left, err, b.s.installing)
	}
	if entries, _ := os.ReadDir(b.s.backup.(*resticEngine).stage); len(entries) != 0 {
		t.Errorf("the staging folder holds %v", entries)
	}
}

func (b *liveBench) wantTree(t *testing.T, want map[string]string) {
	t.Helper()
	got := tree(t, b.live.PublicHTML)
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("the live website has %s", name)
		}
	}
	for name, body := range want {
		if text, ok := got[name]; !ok || text != body {
			t.Errorf("%s is %q (there: %v), want %q", name, text, ok, body)
		}
	}
}

// filled is what the live website's files are after Everything: the copy's,
// with its own where it stays itself.
func (b *liveBench) filled() map[string]string {
	want := map[string]string{
		"index.php": "<?php // the shop, new", "wp-load.php": "<?php // load", "wp-blog-header.php": "<?php // header", "wp-admin/index.php": "<?php // admin, new",
		"wp-content/plugins/shop/shop.php": "<?php // version 2", "wp-content/uploads/2026/shirt.jpg": "a better picture", "wp-content/uploads/2026/copy.jpg": "a picture of the copy", "wp-content/mu-plugins/own.php": "<?php // its own",
		".htaccess": "# new\nRewriteCond %{HTTP_HOST} !^www\\.fixture\\.test$\nRewriteRule (.*) https://www.fixture.test/$1 [R=301,L]\n",
	}
	for _, name := range []string{"wp-config.php", "wp-config.php.bak", ".wp-config.php.swp", "blog/wp-config.php", "blog/wp-config.php.bak", "blog/.wp-config.php.swp", "blog/wp-config-old.bak", "wp-content/plugins/shop/backups/wp-config.php.orig",
		"wp-content/object-cache.php", "wp-content/wflogs/config.php", ".well-known/brand.txt", ".user.ini", "wordfence-waf.php"} {
		want[name] = b.was[name]
	}
	return want
}

func TestPutWordPressLive(t *testing.T) {
	b := newLiveBench(t)
	ctx := context.Background()
	before, copied := recordFor(t, b.s, b.live.ID), tree(t, b.copied.PublicHTML)
	public, err := os.Stat(b.live.PublicHTML)
	if err != nil {
		t.Fatal(err)
	}
	busy := map[string]bool{}
	writes := 0
	b.before = func(r record, path string, args []string) {
		written := path == "wp" && slices.Contains(args, "search-replace") || path == findPath && slices.Contains(args, "-delete") || path == tarPath && slices.Contains(args, "--extract") || path == mariadbPath && r.Account.UID == b.live.UID
		if !written {
			return
		}
		writes++
		if !b.closed(t) {
			t.Errorf("the live website is open while %s %v runs", path, args)
		}
		// Every request still reaches the wp-config.php that answers 503.
		for _, name := range append([]string{".htaccess", "wordfence-waf.php"}, wordPressLiveDoor...) {
			if _, err := os.Stat(filepath.Join(b.live.PublicHTML, name)); err != nil && path == tarPath {
				t.Errorf("a visitor gets another answer than 503 while the files come: %v", err)
			}
		}
		if path == "wp" {
			b.s.mu.Lock()
			busy["live"], busy["copy"] = b.s.installing[b.live.ID], b.s.installing[b.copied.ID]
			b.s.mu.Unlock()
		}
	}
	got, err := b.s.putWordPressLive(ctx, b.live.ID, b.input(), "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if writes < 10 || !busy["live"] || busy["copy"] {
		t.Errorf("%d writes, busy %v", writes, busy)
	}
	if got.Version != "6.9.2" || got.Unread || got.Rules || got.UpdateDatabase || !slices.Equal(got.Replaced, []WordPressCopyAddress{{"www.test.fixture.test", 9}, {"test.fixture.test", 9}}) {
		t.Errorf("result: %+v", got)
	}
	b.wantTree(t, b.filled())
	if now, err := os.Stat(b.live.PublicHTML); err != nil || !os.SameFile(now, public) {
		t.Error("public_html is another folder")
	}
	if recordFor(t, b.s, b.live.ID) != before || !maps.Equal(tree(t, b.copied.PublicHTML), copied) {
		t.Error("the live website's record or the copy's files changed")
	}
	if len(b.sets) != 1 || b.sets[0] != (wordPressLiveKept{"https://www.fixture.test", "https://www.fixture.test", "1"}) {
		t.Errorf("options given back: %+v", b.sets)
	}
	// Every step is one of the two websites', and only the live one's writes.
	loads := b.loads()
	var dumps []int
	for _, c := range b.tools.ran {
		want := b.live.UID
		switch {
		case c.path == mariadbPath && c.uid == 0, c.path == resticPath:
			continue
		case c.path == mariadbDumpPath:
			dumps = append(dumps, c.uid)
			continue
		case c.path == tarPath && slices.Contains(c.args, "--create"):
			want = b.copied.UID
		case c.path == duPath, c.path == findPath && !slices.Contains(c.args, "-delete"):
			continue
		}
		if c.uid != want {
			t.Errorf("%s %v runs as %d", c.path, c.args, c.uid)
		}
	}
	for _, run := range b.runs {
		if changes := slices.Contains(run, "search-replace") || strings.Contains(strings.Join(run, " "), "$wpdb->update"); changes && run[0] != "fixtureacct" {
			t.Errorf("WP-CLI changes something as %s: %v", run[0], run)
		}
	}
	if want := "SET FOREIGN_KEY_CHECKS=0;\nDROP TABLE IF EXISTS `wp_posts`;\nDROP VIEW IF EXISTS `odd``name`;\nSET FOREIGN_KEY_CHECKS=1;\n" + b.tools.dump; len(loads) != 1 || loads[0] != want {
		t.Errorf("loaded: %q", loads)
	}
	// The live database is kept first, and then the copy's is read.
	if !slices.Equal(dumps, []int{b.live.UID, b.copied.UID}) {
		t.Errorf("dumps of %v", dumps)
	}
	b.idle(t)
	if state := b.liveState(t, false); state.State != LiveDone || state.Closed || !state.Replaced || state.Result == nil || state.Result.Version != "6.9.2" {
		t.Errorf("state: %+v", state)
	}

	// The way back right after, as after a failed look at the home page.
	undone, err := b.s.undoWordPressLive(ctx, b.live.ID, b.undoInput(), "test operator")
	if err != nil || !undone.Restored || undone.DatabaseFrom == nil || undone.FilesFrom == nil || time.Since(*undone.DatabaseFrom) > time.Minute {
		t.Fatalf("undo: %+v %v", undone, err)
	}
	b.wantTree(t, b.was)
	if loads = b.loads(); len(loads) != 2 || !strings.HasSuffix(loads[1], b.orders) || !strings.Contains(loads[1], "DROP TABLE IF EXISTS `wp_posts`") {
		t.Errorf("going back loaded %q", loads[1:])
	}
	if b.wayBack() {
		t.Error("the kept database stays on the server")
	}
	// Only public_html went back, not the rest of the home.
	if _, err := os.Lstat(filepath.Join(b.live.Home, "notes.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file of the home came back: %v", err)
	}
	b.idle(t)
	// A second one has nothing to do.
	ran := len(b.tools.ran)
	if undone, err = b.s.undoWordPressLive(ctx, b.live.ID, b.undoInput(), "test operator"); err != nil || !undone.Restored || undone.DatabaseFrom == nil || len(b.tools.ran) != ran {
		t.Errorf("a second undo: %+v %v", undone, err)
	}
	if state := b.liveState(t, false); state.State != LiveUndone || state.Replaced || state.Undone == nil {
		t.Errorf("state: %+v", state)
	}
}

func TestPutWordPressLiveFilesOnly(t *testing.T) {
	b := newLiveBench(t)
	b.state["testacct"]["db_code"] = 60800
	b.state["testacct"]["prefix"] = "other_" // no table goes over
	in := b.input()
	in.FilesOnly = true
	got, err := b.s.putWordPressLive(context.Background(), b.live.ID, in, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if !got.UpdateDatabase || len(got.Replaced) != 0 || len(b.sets) != 0 {
		t.Errorf("result: %+v, options %v", got, b.sets)
	}
	want := b.filled()
	delete(want, "wp-content/uploads/2026/copy.jpg")
	want["wp-content/uploads/2026/shirt.jpg"], want["wp-content/uploads/2026/new.jpg"] = "a picture", "a picture since the copy"
	b.wantTree(t, want)
	for _, c := range b.tools.ran {
		if c.path == mariadbDumpPath || c.path == mariadbPath && c.uid != 0 {
			t.Errorf("the database was touched: %v", c.args)
		}
	}
	for _, run := range b.runs {
		if slices.Contains(run, "search-replace") {
			t.Errorf("the database was searched: %v", run)
		}
	}
	b.idle(t)
	// Going back leaves the pictures alone too: one added since stays.
	putTree(t, b.live.PublicHTML, map[string]string{"wp-content/uploads/2026/later.jpg": "added later"})
	b.tools.ran = nil
	if undone, err := b.s.undoWordPressLive(context.Background(), b.live.ID, b.undoInput(), "test operator"); err != nil || !undone.Restored {
		t.Fatalf("undo: %+v %v", undone, err)
	}
	b.was["wp-content/uploads/2026/later.jpg"] = "added later"
	b.wantTree(t, b.was)
	for _, c := range b.tools.ran {
		if c.path == mariadbPath && c.uid != 0 {
			t.Errorf("going back touched the database: %v", c.args)
		}
	}
}

// A refusal changes nothing, and the check says the same.
func TestPutWordPressLiveRefusals(t *testing.T) {
	everywhere := func(reason string, live bool) (string, string, bool) { return reason, reason, live }
	for name, tc := range map[string]struct {
		change func(t *testing.T, b *liveBench, in *WordPressLiveInput)
		want   func() (check, put string, live bool)
	}{
		"a network, live": {func(_ *testing.T, b *liveBench, _ *WordPressLiveInput) { b.asked["fixtureacct"]["multisite"] = true }, func() (string, string, bool) { return everywhere(CopyMultisite, true) }},
		"a network, copy": {func(_ *testing.T, b *liveBench, _ *WordPressLiveInput) { b.asked["testacct"]["multisite"] = true }, func() (string, string, bool) { return everywhere(CopyMultisite, false) }},
		"no WordPress live": {func(_ *testing.T, b *liveBench, _ *WordPressLiveInput) {
			os.Remove(filepath.Join(b.live.PublicHTML, "wp-config.php"))
		}, func() (string, string, bool) { return everywhere(CopyConfig, true) }},
		"the live one does not start": {func(_ *testing.T, b *liveBench, _ *WordPressLiveInput) {
			b.breaks = func(r record, path string, args []string) bool {
				return path == "wp" && r.Account.ID == b.live.ID
			}
		}, func() (string, string, bool) { return everywhere(CopyStart, true) }},
		"a view in the database": {func(_ *testing.T, b *liveBench, _ *WordPressLiveInput) {
			b.tools.answers["information_schema.VIEWS"] = "view\n"
		}, func() (string, string, bool) { return everywhere(CopyObjects, false) }},
		"an address of another website": {func(_ *testing.T, b *liveBench, _ *WordPressLiveInput) {
			b.state["fixtureacct"]["addresses"] = []string{"https://elsewhere.test"}
		}, func() (string, string, bool) { return everywhere(CopyAddress, true) }},
		"another table prefix": {func(_ *testing.T, b *liveBench, _ *WordPressLiveInput) { b.state["testacct"]["prefix"] = "x_" }, func() (string, string, bool) { return everywhere(CopyPrefix, false) }},
		"files of an older WordPress": {func(_ *testing.T, b *liveBench, in *WordPressLiveInput) {
			in.FilesOnly = true
			b.state["testacct"]["db_code"] = 50000
		}, func() (string, string, bool) { return everywhere(CopyOlder, false) }},
		"uploads among the plugins": {func(_ *testing.T, b *liveBench, in *WordPressLiveInput) {
			in.FilesOnly = true
			b.state["fixtureacct"]["uploads"] = b.live.PublicHTML + "/wp-content"
		}, func() (string, string, bool) { return everywhere(CopyPlace, true) }},
		"a folder that is closed to its user": {func(_ *testing.T, b *liveBench, _ *WordPressLiveInput) {
			run := b.s.backup.(*resticEngine).run
			b.s.backup.(*resticEngine).run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
				if c.path == findPath && slices.Contains(c.args, "-writable") && c.uid == b.live.UID {
					return []byte(b.live.PublicHTML + "/locked\n"), 0, nil
				}
				return run(ctx, c)
			}
		}, func() (string, string, bool) { return everywhere(CopyLocked, true) }},
		"a full disk":    {func(_ *testing.T, b *liveBench, _ *WordPressLiveInput) { b.fullDisk() }, func() (string, string, bool) { return everywhere(CopyServerSpace, false) }},
		"another backup": {func(_ *testing.T, _ *liveBench, in *WordPressLiveInput) { in.Backup = strings.Repeat("a", 64) }, func() (string, string, bool) { return "", CopyBackup, true }},
		"an old backup":  {func(t *testing.T, b *liveBench, _ *WordPressLiveInput) { b.backUp(t, time.Now().Add(-25*time.Hour)) }, func() (string, string, bool) { return "", CopyBackup, true }},
		"a backup without the database": {func(_ *testing.T, b *liveBench, _ *WordPressLiveInput) {
			b.tools.snapshots = strings.Replace(b.tools.snapshots, databaseTag("fixtureacct_wp"), databaseTag("fixtureacct_other"), 1)
		}, func() (string, string, bool) { return "", CopyBackup, true }},
	} {
		t.Run(name, func(t *testing.T) {
			b := newLiveBench(t)
			in := b.input()
			tc.change(t, b, &in)
			was := tree(t, b.live.PublicHTML)
			check, put, live := tc.want()
			same := func(err error, want string) bool {
				var failed *WordPressCopyError
				return want == "" && err == nil || errors.As(err, &failed) && failed.Reason == want && failed.Live == live
			}
			if _, err := b.s.checkWordPressLive(context.Background(), b.live.ID, in.check(), "test operator"); !same(err, check) {
				t.Errorf("check: %v %+v", err, err)
			}
			if _, err := b.s.putWordPressLive(context.Background(), b.live.ID, in, "test operator"); !same(err, put) {
				t.Errorf("put live: %v %+v", err, err)
			}
			b.breaks = nil
			b.wantTree(t, was)
			b.idle(t)
			if undone, err := b.s.undoWordPressLive(context.Background(), b.live.ID, b.undoInput(), "test operator"); err != nil || undone.Restored {
				t.Errorf("there was something to undo: %+v %v", undone, err)
			}
		})
	}
}

func TestPutWordPressLiveNeedsBothWebsitesAsSeen(t *testing.T) {
	ctx := context.Background()
	b := newLiveBench(t)
	for name, tc := range map[string]struct {
		change func(*WordPressLiveInput)
		want   error
	}{
		"onto itself":                 {func(in *WordPressLiveInput) { in.Source = b.live.ID }, ErrInvalid},
		"no backup":                   {func(in *WordPressLiveInput) { in.Backup = "latest" }, ErrInvalid},
		"a live website that changed": {func(in *WordPressLiveInput) { in.ExpectedRevision++ }, ErrConflict},
		"a copy that changed":         {func(in *WordPressLiveInput) { in.SourceRevision++ }, ErrConflict},
		"no such copy":                {func(in *WordPressLiveInput) { in.Source = strings.Repeat("9", 32) }, ErrNotFound},
	} {
		in := b.input()
		tc.change(&in)
		if _, err := b.s.putWordPressLive(ctx, b.live.ID, in, "test operator"); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
		b.idle(t)
	}
	for _, id := range []string{b.live.ID, b.copied.ID} {
		b.s.installing = map[string]bool{id: true}
		if _, err := b.s.putWordPressLive(ctx, b.live.ID, b.input(), "test operator"); !errors.Is(err, ErrConflict) || len(b.s.installing) != 1 {
			t.Errorf("a busy website: %v, holds %v", err, b.s.installing)
		}
	}
	b.s.installing = nil
	b.wantTree(t, b.was)
}

// Each step that fails leaves the live website closed, and going back makes it
// what it was. A step of going back that fails leaves it closed too, and the
// next try ends well.
func TestPutWordPressLiveStopsAndGoesBack(t *testing.T) {
	step := func(path, arg string) func(b *liveBench) {
		return func(b *liveBench) {
			b.breaks = func(_ record, p string, args []string) bool {
				return p == path && slices.Contains(args, arg) && b.closed(t)
			}
		}
	}
	for name, tc := range map[string]struct {
		change func(b *liveBench)
		want   string
	}{
		"the load":             {func(b *liveBench) { b.tools.failLoad = true }, CopyLoad},
		"taking files away":    {step(findPath, "-delete"), CopyClear},
		"reading the files":    {step(tarPath, "--create"), CopyFiles},
		"writing the files":    {step(tarPath, "--extract"), CopyFiles},
		"the addresses":        {step("wp", "search-replace"), CopyAddresses},
		"the last run":         {step("wp", "eval"), CopyCheck},
		"another address":      {func(b *liveBench) { b.after = map[string]any{"addresses": []string{"https://test.fixture.test"}} }, CopyCheck},
		"search engines out":   {func(b *liveBench) { b.after = map[string]any{"kept": map[string]string{"blog_public": "0"}} }, CopyCheck},
		"its mail held":        {func(b *liveBench) { b.after = map[string]any{"held": true} }, CopyCheck},
		"no timed jobs":        {func(b *liveBench) { b.after = map[string]any{"timed": false} }, CopyCheck},
		"the web server stops": {func(b *liveBench) { b.f.grantRefused = "fixtureacct" }, CopyWeb},
	} {
		t.Run(name, func(t *testing.T) {
			b := newLiveBench(t)
			tc.change(b)
			ctx := context.Background()
			if _, err := b.s.putWordPressLive(ctx, b.live.ID, b.input(), "test operator"); copyReason(err) != tc.want {
				t.Fatalf("%v", err)
			}
			if !b.closed(t) {
				t.Error("half a website is open")
			}
			b.idle(t)
			b.breaks, b.after, b.tools.failSQL, b.tools.failLoad, b.f.grantRefused = nil, nil, "", true, ""
			if _, err := b.s.undoWordPressLive(ctx, b.live.ID, b.undoInput(), "test operator"); err == nil || !b.closed(t) {
				t.Errorf("going back without its database: %v, closed %v", err, b.closed(t))
			}
			b.idle(t)
			if state := b.liveState(t, true); state.State != LiveFilling || !state.Closed {
				t.Errorf("state: %+v", state)
			}
			b.tools.failLoad = false
			if undone, err := b.s.undoWordPressLive(ctx, b.live.ID, b.undoInput(), "test operator"); err != nil || !undone.Restored {
				t.Fatalf("going back: %+v %v", undone, err)
			}
			b.wantTree(t, b.was)
			b.idle(t)
			// Every order is there: the last load is the dump of after the closing.
			if loads := b.loads(); !strings.HasSuffix(loads[len(loads)-1], b.orders) {
				t.Errorf("loaded %q", loads[len(loads)-1])
			}
		})
	}
}

// What the live website did not have goes again, and its own folders stay
// closed while the copy's files come.
func TestPutWordPressLiveKeepsFoldersClosed(t *testing.T) {
	b := newLiveBench(t)
	ctx := context.Background()
	for _, name := range wordPressLiveOwn {
		if err := os.Remove(filepath.Join(b.live.PublicHTML, name)); err != nil {
			t.Fatal(err)
		}
	}
	a, err := b.s.changeProtection(ctx, b.live.ID, ProtectionInput{Change: ProtectFolder, Folder: "/wp-content/", User: "ada", Password: "a-folder-password", ExpectedRevision: b.live.Revision, Reason: "Close it"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	b.live = a
	protection := recordFor(t, b.s, b.live.ID).Protection
	b.backUp(t, time.Now())
	putTree(t, b.copied.PublicHTML, map[string]string{"private/.htaccess": "Require all denied\n", "private/list.csv": "names"})
	checked := false
	b.before = func(_ record, path string, args []string) {
		if path == tarPath && slices.Contains(args, "--extract") {
			checked = true
			if len(b.s.access[b.live.ID].Rules) != 1 {
				t.Errorf("the files come before their folder is closed: %+v", b.s.access[b.live.ID])
			}
		}
	}
	if _, err = b.s.putWordPressLive(ctx, b.live.ID, b.input(), "test operator"); err != nil || !checked {
		t.Fatal(err)
	}
	if recordFor(t, b.s, b.live.ID).Protection != protection || len(b.s.access[b.live.ID].Rules) != 1 {
		t.Error("the protected folders changed")
	}
	if _, err := os.Stat(filepath.Join(b.live.PublicHTML, ".user.ini")); err != nil {
		t.Error(err)
	}
	if _, err = b.s.undoWordPressLive(ctx, b.live.ID, b.undoInput(), "test operator"); err != nil {
		t.Fatal(err)
	}
	b.wantTree(t, b.was)
	if len(b.s.access[b.live.ID].Rules) != 0 {
		t.Errorf("the copy's closed folder stays: %+v", b.s.access[b.live.ID])
	}
}

// The staged backup holds names its owner made: none of them leads the broker,
// which is root, out of the staging folder.
func TestStageWebsiteFollowsNoLink(t *testing.T) {
	outside := t.TempDir()
	putTree(t, outside, map[string]string{"uploads/keep.txt": "not yours", "wp-config.php": "not yours"})
	stage := t.TempDir()
	putTree(t, stage+"/files", map[string]string{"public_html/wp-config.php": "<?php", "mail/a": "a"})
	if err := os.Symlink(outside, stage+"/files/public_html/wp-content"); err != nil {
		t.Fatal(err)
	}
	if err := stageWebsite(stage, []string{"wp-content/uploads"}); err == nil {
		t.Error("a link out of the folder was followed")
	}
	if got := tree(t, outside); len(got) != 2 {
		t.Errorf("outside is left with %v", got)
	}
	os.Remove(stage + "/files/public_html/wp-content")
	if err := stageWebsite(stage, []string{"wp-content/uploads"}); err != nil {
		t.Fatal(err)
	}
	// Its wp-config.php would open the website.
	if got := tree(t, stage+"/files"); len(got) != 0 {
		t.Errorf("staged: %v", got)
	}
	if err := os.Symlink(outside+"/wp-config.php", stage+"/files/public_html/wp-config.php"); err != nil {
		t.Fatal(err)
	}
	if err := stageWebsite(stage, nil); err == nil {
		t.Error("a linked wp-config.php was taken")
	}
}

func TestWordPressLiveUploads(t *testing.T) {
	const public = "/home/shop/public_html"
	for dir, want := range map[string]string{
		public + "/wp-content/uploads": "wp-content/uploads", public + "/files/": "files", public + "/wp-content/my files": "wp-content/my files",
		public: "", public + "/wp-content": "", public + "/wp-content/plugins": "", public + "/wp-content/plugins/x": "", public + "/../other": "", "/var/uploads": "", public + "/up*": "", public + "/.hidden": "", public + "/wp-admin/x": "",
	} {
		if got, ok := wordPressLiveUploads(dir, public); got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", dir, got, ok, want)
		}
	}
}

func TestDropContentsSQL(t *testing.T) {
	for _, listed := range []string{"table\tzz\n", "table\t\n", "routine\t61\n", "table\t00\n", "table\tff\n"} {
		if sql, err := dropContentsSQL(listed); err == nil {
			t.Errorf("%q became %q", listed, sql)
		}
	}
}

func TestWordPressLiveOverTheSocket(t *testing.T) {
	b := newLiveBench(t)
	socket := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler(b.s), ReadTimeout: 100 * time.Millisecond, WriteTimeout: 100 * time.Millisecond}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	c := testSocketClient(socket).(WordPressLiveService)
	ctx := context.Background()
	in := b.input()
	check, err := c.CheckWordPressLive(ctx, b.live.ID, in.check(), "test operator")
	if err != nil || check.Version != "6.9.2" || check.NeedBytes == 0 {
		t.Fatalf("check: %+v %v", check, err)
	}
	// A refusal keeps its reason, and which website it is about.
	in.Backup = strings.Repeat("a", 64)
	var failed *WordPressCopyError
	if _, err = c.PutWordPressLive(ctx, b.live.ID, in, "test operator"); !errors.As(err, &failed) || failed.Reason != CopyBackup || !failed.Live {
		t.Fatalf("with another backup: %v", err)
	}
	// A caller that goes away ends it, and the website stays closed.
	leaving, cancel := context.WithCancel(ctx)
	b.before = func(_ record, path string, args []string) {
		if path == tarPath {
			cancel()
			time.Sleep(200 * time.Millisecond)
		}
	}
	if _, err = c.PutWordPressLive(leaving, b.live.ID, b.input(), "test operator"); err == nil {
		t.Fatal("it ended well without its caller")
	}
	var undone WordPressLiveUndoResult
	for range 100 {
		if undone, err = c.UndoWordPressLive(ctx, b.live.ID, b.undoInput(), "test operator"); !errors.Is(err, ErrConflict) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil || !undone.Restored {
		t.Fatalf("undo: %+v %v", undone, err)
	}
	b.wantTree(t, b.was)
	// Put live in full, with the clock of the server's own limits gone.
	b.before = nil
	if got, err := c.PutWordPressLive(ctx, b.live.ID, b.input(), "test operator"); err != nil || len(got.Replaced) != 2 {
		t.Fatalf("put live: %+v %v", got, err)
	}
	b.wantTree(t, b.filled())
}
