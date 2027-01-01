//go:build linux

package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/htaccess"
)

// copyBench is a store with two live websites, the source with a WordPress on
// the disk, and the real steps of a copy. tar, du and ls run for real, as the
// test's own user; MariaDB and WP-CLI answer as told.
type copyBench struct {
	s     *store
	f     *fakeNative
	tools *fakeTools
	from  Account
	to    Account
	mu    sync.Mutex
	says  map[string]any
	runs  [][]string
	// before, when set, runs before each WP-CLI run and each program.
	before func(r record, path string, args []string)
	fail   string // a WP-CLI command that fails
}

const shopConfig = `<?php
define( 'DB_NAME', 'fixtureacct_wp' );
define( 'DB_USER', 'fixtureacct_wp' );
define( 'DB_PASSWORD', 'the-shop-password' );
define( 'DB_HOST', '127.0.0.1' );
define( 'AUTH_KEY', 'the-shop-key' );
define( 'WP_CACHE_KEY_SALT', 'the-shop-cache' );
define( 'WP_HOME', 'https://www.fixture.test' );
$table_prefix = 'wp_';
require_once ABSPATH . 'wp-settings.php';
`

func newCopyBench(t *testing.T) *copyBench {
	t.Helper()
	s, f := webStore(t)
	e, tools, _ := testEngine(t)
	b := &copyBench{s: s, f: f, tools: tools, says: map[string]any{"version": "6.9.1", "multisite": false, "inside": true, "db_name": "fixtureacct_wp", "db_host": "127.0.0.1", "addresses": []string{"https://www.fixture.test", "http://fixture.test"}}}
	tools.answers = map[string]string{"SUM(DATA_LENGTH": "4096\n", "COUNT(*) FROM information_schema.TABLES": "0\n"}
	tools.dump = "CREATE TABLE `wp_posts` (`ID` bigint);\n"
	e.run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		if b.before != nil {
			b.before(record{Account: Account{UID: c.uid}}, c.path, c.args)
		}
		if c.path == tarPath || c.path == duPath || c.path == lsPath {
			if c.uid == 0 || c.memory == 0 {
				t.Errorf("%s runs as root or without a bound", c.path)
			}
			c.uid, c.gid = 0, 0
			return runBackupCommand(ctx, c)
		}
		return tools.run(ctx, c)
	}
	s.backup = e
	s.wordPressCopies = &siteCopier{e: e, x: &exporter{dir: e.stage, e: e, statement: WordPressCopyDumpStatement}, homes: t.TempDir(), tools: func() error { return nil }, disk: func(string) (uint64, error) { return 1, nil }, cli: b.wpcli}
	b.from = liveSite(t, s, createFixture(t, s))
	b.to = liveSite(t, s, createFixtureNamed(t, s, "testacct", "test.fixture.test"))
	for name, body := range map[string]string{
		"index.php": "<?php // the shop", "wp-config.php": shopConfig, "wp-config.php.bak": shopConfig, ".wp-config.php.swp": shopConfig,
		"wp-content/uploads/2026/shirt.jpg": "a picture", "wp-content/cache/page.html": "a page of the shop", "wp-content/object-cache.php": "<?php // the shop's cache",
		"wp-content/plugins/shop/wp-config-sample.php": "<?php // a plugin's own file", "blog/wp-config.php": shopConfig, "blog/wp-config.php.bak": shopConfig, "blog/.wp-config.php.swp": shopConfig, "blog/wp-config-old.bak": shopConfig,
		"wp-content/plugins/shop/backups/wp-config.php.orig": shopConfig, "blog/wp-config-sample.php": "<?php // WordPress's own sample", "blog/index.php": "<?php // the blog",
		".user.ini": "auto_prepend_file = '" + b.from.Home + "/public_html/wordfence-waf.php'\n",
		".htaccess": "RewriteCond %{HTTP_HOST} !^www\\.fixture\\.test$\nRewriteRule (.*) https://www.fixture.test/$1 [R=301,L]\n",
	} {
		p := filepath.Join(b.from.PublicHTML, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(b.from.PublicHTML, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b.to.PublicHTML, 0o750); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *copyBench) wpcli(ctx context.Context, r record, stdout, stderr io.Writer, args ...string) (int, error) {
	if _, bounded := ctx.Deadline(); !bounded {
		return -1, ErrUnavailable
	}
	if b.before != nil {
		b.before(r, "wp", args)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.runs = append(b.runs, append([]string{r.Account.Username}, args...))
	if b.fail != "" && slices.Contains(args, b.fail) {
		io.WriteString(stderr, "Error: it did not work\n#0 a stack trace")
		return 1, nil
	}
	if slices.Contains(args, "search-replace") {
		io.WriteString(stdout, "3\n")
		return 0, nil
	}
	says := b.says
	if strings.Contains(strings.Join(args, " "), "blog_public") {
		says = map[string]any{"version": "6.9.1", "db_name": "testacct_wp", "public": "0", "timed": false, "mail": false, "addresses": []string{"https://test.fixture.test", "https://test.fixture.test"}}
		if over, ok := b.says["finished"].(map[string]any); ok {
			for k, v := range over {
				says[k] = v
			}
		}
	}
	line, _ := json.Marshal(says)
	io.WriteString(stdout, "a plugin's notice\nsifruno-copy:"+string(line)+"\n")
	return 0, nil
}

func (b *copyBench) input() WordPressCopyInput {
	return WordPressCopyInput{ExpectedRevision: b.to.Revision, Source: b.from.ID, SourceRevision: b.from.Revision, HTTPS: true, DBName: "testacct_wp", DBUser: "testacct_wp", DBPassword: "a-new-password", Reason: "Test copy"}
}

func copyReason(err error) string {
	var failed *WordPressCopyError
	if errors.As(err, &failed) {
		return failed.Reason
	}
	return ""
}

func TestCopyWordPress(t *testing.T) {
	b := newCopyBench(t)
	ctx := context.Background()
	source := recordFor(t, b.s, b.from.ID)
	busy := map[string]bool{}
	b.before = func(r record, path string, args []string) {
		if path == "wp" && r.Account.ID == b.to.ID {
			b.s.mu.Lock()
			busy["source"], busy["copy"] = b.s.installing[b.from.ID], b.s.installing[b.to.ID]
			b.s.mu.Unlock()
			config, _ := os.ReadFile(filepath.Join(b.to.PublicHTML, "wp-config.php"))
			if !strings.Contains(string(config), "http_response_code( 503 )") {
				t.Error("the copy is open before its addresses are its own")
			}
		}
	}
	got, err := b.s.copyWordPress(ctx, b.to.ID, b.input(), "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if busy["source"] || !busy["copy"] || len(b.s.installing) != 0 {
		t.Fatalf("busy while the copy's database is changed: %v, and after it: %v", busy, b.s.installing)
	}
	if got.Version != "6.9.1" || got.Revision != recordFor(t, b.s, b.to.ID).Account.Revision || got.Unread || got.Rules ||
		!slices.Equal(got.Replaced, []WordPressCopyAddress{{"www.fixture.test", 9}, {"fixture.test", 9}}) {
		t.Fatalf("result: %+v", got)
	}
	if recordFor(t, b.s, b.from.ID) != source {
		t.Fatal("a copy changed the source's record")
	}
	read := func(name string) string {
		body, err := os.ReadFile(filepath.Join(b.to.PublicHTML, name))
		if err != nil {
			t.Error(err)
		}
		return string(body)
	}
	config := read("wp-config.php")
	for _, gone := range []string{"the-shop", "fixtureacct", "www.fixture.test", "503"} {
		if strings.Contains(config, gone) {
			t.Errorf("the copy's wp-config.php has %q:\n%s", gone, config)
		}
	}
	for _, want := range []string{"'testacct_wp'", "'a-new-password'", "'https://test.fixture.test'", "'DISABLE_WP_CRON', true"} {
		if !strings.Contains(config, want) {
			t.Errorf("the copy's wp-config.php has no %s:\n%s", want, config)
		}
	}
	if info, err := os.Stat(filepath.Join(b.to.PublicHTML, "wp-config.php")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("wp-config.php: %v %v", info, err)
	}
	if read("wp-content/uploads/2026/shirt.jpg") != "a picture" || read("wp-content/plugins/shop/wp-config-sample.php") == "" || read("blog/wp-config-sample.php") == "" || read("blog/index.php") == "" ||
		read("wp-content/mu-plugins/sifruno-test-copy.php") != string(wordPressCopyMail) ||
		!strings.Contains(read(".user.ini"), b.to.Home+"/public_html/wordfence-waf.php") || !strings.Contains(read(".htaccess"), `!^test\.fixture\.test$`) {
		t.Error("a file of the copy is not as it should be")
	}
	// No file of the copy has the source's database password.
	for _, left := range []string{"wp-config.php.bak", ".wp-config.php.swp", "wp-content/cache", "wp-content/object-cache.php",
		"blog/wp-config.php", "blog/wp-config.php.bak", "blog/.wp-config.php.swp", "blog/wp-config-old.bak", "wp-content/plugins/shop/backups/wp-config.php.orig"} {
		if _, err := os.Lstat(filepath.Join(b.to.PublicHTML, left)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the copy has %s: %v", left, err)
		}
	}
	filepath.WalkDir(b.to.PublicHTML, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if body, _ := os.ReadFile(path); strings.Contains(string(body), "the-shop-password") {
				t.Errorf("the copy's %s has the source's database password", path)
			}
		}
		return nil
	})
	if target, err := os.Readlink(filepath.Join(b.to.PublicHTML, "link")); err != nil || target != "/etc/passwd" {
		t.Errorf("a link is not copied as one: %q %v", target, err)
	}
	// The source is read, and only the copy's user writes.
	for _, run := range b.runs {
		writes := slices.Contains(run, "search-replace") || strings.Contains(strings.Join(run, " "), "update_option")
		if (run[0] == "testacct") != writes || slices.Contains(run, "a-new-password") {
			t.Errorf("WP-CLI as %s: %v", run[0], run)
		}
	}
	for _, c := range b.tools.ran {
		if c.path == mariadbDumpPath && c.uid != b.from.UID || c.path == mariadbPath && c.uid != 0 && c.uid != b.to.UID || strings.Contains(strings.Join(c.args, " "), "password=") {
			t.Errorf("%s as %d: %v", c.path, c.uid, c.args)
		}
	}
	sql := strings.Join(b.tools.sql, "")
	if !strings.Contains(sql, "GRANT SELECT, LOCK TABLES ON `fixtureacct\\_wp`.*") || strings.Count(sql, "DROP USER IF EXISTS") < 2 {
		t.Errorf("root's SQL:\n%s", sql)
	}
	if left, err := b.s.leftovers(); err != nil || len(left) != 0 {
		t.Errorf("leftovers: %v %v", left, err)
	}
	if entries, _ := os.ReadDir(b.s.backup.(*resticEngine).stage); len(entries) != 0 {
		t.Errorf("the staging folder holds %v", entries)
	}
}

// What the source closes is closed on the copy, and is before the files come.
func TestCopyWordPressKeepsFoldersClosed(t *testing.T) {
	b := newCopyBench(t)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Join(b.from.PublicHTML, "private"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.from.PublicHTML, "private/.htaccess"), []byte("Require all denied\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := b.s.changeProtection(ctx, b.from.ID, ProtectionInput{Change: ProtectFolder, Folder: "/wp-content/", User: "ada", Password: "a-folder-password", ExpectedRevision: b.from.Revision, Reason: "Close it"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	b.from = a
	checked := false
	b.before = func(_ record, path string, args []string) {
		if path == tarPath && slices.Contains(args, "--extract") {
			checked = true
			if len(b.s.access[b.to.ID].Rules) != 1 || recordFor(t, b.s, b.to.ID).Protection != recordFor(t, b.s, b.from.ID).Protection {
				t.Error("the files come before the folders are closed")
			}
		}
	}
	got, err := b.s.copyWordPress(ctx, b.to.ID, b.input(), "test operator")
	if err != nil || !checked {
		t.Fatal(err)
	}
	if got.Revision != b.to.Revision+1 || len(b.s.access[b.to.ID].Rules) != 1 {
		t.Fatalf("after the copy: %+v %+v", got, b.s.access[b.to.ID])
	}
}

func TestWordPressCopyRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, b *copyBench)
		want   string
	}{
		"no WordPress":         {func(t *testing.T, b *copyBench) { os.Remove(filepath.Join(b.from.PublicHTML, "wp-config.php")) }, CopyConfig},
		"wp-config.php a link": {func(t *testing.T, b *copyBench) { swapForLink(t, filepath.Join(b.from.PublicHTML, "wp-config.php")) }, CopyConfig},
		"computed settings": {func(t *testing.T, b *copyBench) {
			writeConfig(t, b, strings.Replace(shopConfig, "'the-shop-password'", "getenv('P')", 1))
		}, CopyConfig},
		"another database at work": {func(t *testing.T, b *copyBench) { b.says["db_name"] = "fixtureacct_other" }, CopyConfig},
		"a neighbour's database": {func(t *testing.T, b *copyBench) {
			writeConfig(t, b, strings.ReplaceAll(shopConfig, "'fixtureacct_wp'", "'testacct_wp'"))
			b.says["db_name"] = "testacct_wp"
		}, CopyDatabase},
		"a database elsewhere": {func(t *testing.T, b *copyBench) { b.says["db_host"] = "db.example.net" }, CopyDatabase},
		"multisite":            {func(t *testing.T, b *copyBench) { b.says["multisite"] = true }, CopyMultisite},
		"multisite by its settings": {func(t *testing.T, b *copyBench) {
			writeConfig(t, b, strings.Replace(shopConfig, "$table_prefix", "define('MULTISITE', true);\n$table_prefix", 1))
		}, CopyMultisite},
		"plugins elsewhere":   {func(t *testing.T, b *copyBench) { b.says["inside"] = false }, CopyPlace},
		"does not start":      {func(t *testing.T, b *copyBench) { b.fail = "eval" }, CopyStart},
		"a view":              {func(t *testing.T, b *copyBench) { b.tools.answers["information_schema.VIEWS"] = "view\n" }, CopyObjects},
		"a disk that is full": {func(t *testing.T, b *copyBench) { b.fullDisk() }, CopyServerSpace},
		"a plan that is full": {func(t *testing.T, b *copyBench) { b.fullPlan(t) }, CopyPlanSpace},
	} {
		t.Run(name, func(t *testing.T) {
			b := newCopyBench(t)
			tc.change(t, b)
			ctx := context.Background()
			_, err := b.s.checkWordPressCopy(ctx, b.from.ID, WordPressCopyCheckInput{b.from.Revision}, "test operator")
			if copyReason(err) != tc.want {
				t.Errorf("check: %v", err)
			}
			// The copy itself checks again, and has made nothing then.
			_, err = b.s.copyWordPress(ctx, b.to.ID, b.input(), "test operator")
			if copyReason(err) != tc.want {
				t.Errorf("copy: %v", err)
			}
			if entries, _ := os.ReadDir(b.to.PublicHTML); len(entries) != 0 || recordFor(t, b.s, b.to.ID).Account.Revision != b.to.Revision || len(b.s.installing) != 0 {
				t.Errorf("a refused copy made %v, or holds %v", entries, b.s.installing)
			}
		})
	}
}

func (b *copyBench) fullDisk() {
	b.s.backup.(*resticEngine).space = func(string) (uint64, uint64, uint64, error) { return 2 << 30, 40 << 30, 4096, nil }
	b.tools.answers["SUM(DATA_LENGTH"] = "900000000\n"
}

func (b *copyBench) fullPlan(t *testing.T) {
	b.s.wordPressCopies.(*siteCopier).e.run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		if c.path == duPath {
			return []byte("du: cannot read directory 'x': Permission denied\n734003200\t" + b.from.PublicHTML + "\n"), 1, nil
		}
		return b.tools.run(ctx, c)
	}
}

func writeConfig(t *testing.T, b *copyBench, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(b.from.PublicHTML, "wp-config.php"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func swapForLink(t *testing.T, path string) {
	t.Helper()
	if err := os.Rename(path, path+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".real", path); err != nil {
		t.Fatal(err)
	}
}

// A copy never writes into a website that has anything, whoever asks.
func TestCopyWordPressNeedsAnEmptyWebsite(t *testing.T) {
	ctx := context.Background()
	b := newCopyBench(t)
	if err := os.WriteFile(filepath.Join(b.to.PublicHTML, "index.html"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.copyWordPress(ctx, b.to.ID, b.input(), "test operator"); copyReason(err) != CopyNotEmpty {
		t.Fatalf("into a folder with a file: %v", err)
	}
	b = newCopyBench(t)
	b.tools.answers["COUNT(*) FROM information_schema.TABLES"] = "12\n"
	if _, err := b.s.copyWordPress(ctx, b.to.ID, b.input(), "test operator"); copyReason(err) != CopyNotEmpty {
		t.Fatalf("into a database with tables: %v", err)
	}
	b = newCopyBench(t)
	for name, change := range map[string]func(*WordPressCopyInput){
		"onto itself":                   func(in *WordPressCopyInput) { in.Source = b.to.ID },
		"into the source's database":    func(in *WordPressCopyInput) { in.DBName = "fixtureacct_wp" },
		"as the source's database user": func(in *WordPressCopyInput) { in.DBUser = "fixtureacct_wp" },
		"without a password":            func(in *WordPressCopyInput) { in.DBPassword = "" },
	} {
		in := b.input()
		change(&in)
		if _, err := b.s.copyWordPress(ctx, b.to.ID, in, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	in := b.input()
	in.SourceRevision++
	if _, err := b.s.copyWordPress(ctx, b.to.ID, in, "test operator"); !errors.Is(err, ErrConflict) || len(b.s.installing) != 0 {
		t.Errorf("a source that changed: %v", err)
	}
	// testacct_x_wp carries testacct's username, and is testacct_x's.
	createFixtureNamed(t, b.s, "testacct_x", "x.fixture.test")
	for name, change := range map[string]func(*WordPressCopyInput){
		"into a neighbour's database":    func(in *WordPressCopyInput) { in.DBName = "testacct_x_wp" },
		"as a neighbour's database user": func(in *WordPressCopyInput) { in.DBUser = "testacct_x_wp" },
	} {
		in := b.input()
		change(&in)
		if _, err := b.s.copyWordPress(ctx, b.to.ID, in, "test operator"); !errors.Is(err, ErrInvalid) || len(b.s.installing) != 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOwnsCopyDatabase(t *testing.T) {
	names := []string{"bob", "bob_x", "ann"}
	for _, tc := range []struct {
		db, user string
		owns     bool
	}{
		{"bob_wp", "bob_wp", true},
		{"bob_x_data", "bob_wp", false},
		{"bob_wp", "bob_x_data", false},
		{"ann_wp", "bob_wp", false},
		{"bob_", "bob_wp", false},
		{"bobwp", "bob_wp", false},
	} {
		if got := ownsCopyDatabase(WordPressCopyInput{DBName: tc.db, DBUser: tc.user}, "bob", names); got != tc.owns {
			t.Errorf("bob owns %s and %s: %v, want %v", tc.db, tc.user, got, tc.owns)
		}
	}
	// Whose it is cannot be told while bob is there, as for a source's.
	if ownsCopyDatabase(WordPressCopyInput{DBName: "bob_x_data", DBUser: "bob_x_data"}, "bob_x", names) {
		t.Error("bob_x owns a name that bob's could be")
	}
	if !ownsCopyDatabase(WordPressCopyInput{DBName: "bob_x_data", DBUser: "bob_x_data"}, "bob_x", []string{"bob_x", "ann"}) {
		t.Error("bob_x does not own its own database")
	}
}

// A copy that stops leaves nothing of root's, holds neither website, and says
// which step it was.
func TestCopyWordPressStops(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(b *copyBench)
		want   string
	}{
		"the dump":      {func(b *copyBench) { b.tools.failSQL = "CREATE USER" }, CopyDump},
		"the load":      {func(b *copyBench) { b.tools.failLoad = true }, CopyLoad},
		"the addresses": {func(b *copyBench) { b.fail = "search-replace" }, CopyAddresses},
		"still the source's address": {func(b *copyBench) {
			b.says["finished"] = map[string]any{"addresses": []string{"https://www.fixture.test"}}
		}, CopyCheck},
		"search engines let in":   {func(b *copyBench) { b.says["finished"] = map[string]any{"public": "1"} }, CopyCheck},
		"another database":        {func(b *copyBench) { b.says["finished"] = map[string]any{"db_name": "fixtureacct_wp"} }, CopyCheck},
		"timed jobs still on":     {func(b *copyBench) { b.says["finished"] = map[string]any{"timed": true} }, CopyCheck},
		"mail that is not held":   {func(b *copyBench) { b.says["finished"] = map[string]any{"mail": true} }, CopyCheck},
		"a web server that stops": {func(b *copyBench) { b.f.grantRefused = "testacct" }, CopyWeb},
	} {
		t.Run(name, func(t *testing.T) {
			b := newCopyBench(t)
			tc.change(b)
			_, err := b.s.copyWordPress(context.Background(), b.to.ID, b.input(), "test operator")
			if copyReason(err) != tc.want || strings.Contains(err.Error(), "the-shop") {
				t.Fatalf("%v", err)
			}
			config, _ := os.ReadFile(filepath.Join(b.to.PublicHTML, "wp-config.php"))
			if !strings.Contains(string(config), "503") {
				t.Errorf("half a copy is open:\n%s", config)
			}
			if left, err := b.s.leftovers(); err != nil || len(left) != 0 || len(b.s.installing) != 0 {
				t.Errorf("it leaves %v and holds %v", left, b.s.installing)
			}
		})
	}
}

// Each WP-CLI run in the copy has a short limit of its own, which the website's
// own code cannot hold it past: a run that reaches it ends the copy, and says
// which run it was.
func TestCopyWordPressRunsHaveALimitEach(t *testing.T) {
	b := newCopyBench(t)
	copier := b.s.wordPressCopies.(*siteCopier)
	wpcli := copier.cli
	var left []time.Duration
	copier.cli = func(ctx context.Context, r record, stdout, stderr io.Writer, args ...string) (int, error) {
		if r.Account.ID == b.to.ID {
			deadline, _ := ctx.Deadline()
			left = append(left, time.Until(deadline))
		}
		return wpcli(ctx, r, stdout, stderr, args...)
	}
	if _, err := b.s.copyWordPress(context.Background(), b.to.ID, b.input(), "test operator"); err != nil {
		t.Fatal(err)
	}
	// Eleven passes for two names, and the last run.
	if len(left) != 12 || slices.ContainsFunc(left, func(d time.Duration) bool {
		return d > WordPressCopyRunTimeout || d < WordPressCopyRunTimeout-time.Minute
	}) {
		t.Fatalf("time left for each run in the copy: %v", left)
	}

	for step, hangs := range map[string]string{"addresses": "search-replace", "finish": "blog_public"} {
		t.Run(step, func(t *testing.T) {
			b := newCopyBench(t)
			b.s.wordPressCopyRunLimit = 50 * time.Millisecond
			copier := b.s.wordPressCopies.(*siteCopier)
			wpcli := copier.cli
			copier.cli = func(ctx context.Context, r record, stdout, stderr io.Writer, args ...string) (int, error) {
				if strings.Contains(strings.Join(args, " "), hangs) {
					<-ctx.Done()
					return -1, ErrUnavailable
				}
				return wpcli(ctx, r, stdout, stderr, args...)
			}
			began := time.Now()
			_, err := b.s.copyWordPress(context.Background(), b.to.ID, b.input(), "test operator")
			var failed *WordPressCopyError
			if !errors.As(err, &failed) || failed.Reason != CopySlowRun || failed.Detail != step || time.Since(began) > 10*time.Second {
				t.Fatalf("after %s: %v %+v", time.Since(began), err, failed)
			}
			config, _ := os.ReadFile(filepath.Join(b.to.PublicHTML, "wp-config.php"))
			if !strings.Contains(string(config), "503") {
				t.Errorf("half a copy is open:\n%s", config)
			}
			if left, err := b.s.leftovers(); err != nil || len(left) != 0 || len(b.s.installing) != 0 {
				t.Errorf("it leaves %v and holds %v", left, b.s.installing)
			}
		})
	}
}

// The source's dump waits for a locked table, or reads one, for
// WordPressCopyDumpStatement at most, and says so when MariaDB ends it.
func TestCopyWordPressDumpHasAStatementLimit(t *testing.T) {
	if got := newSiteCopier(&linuxSystem{}, &resticEngine{}, t.TempDir()).x.statement; got != WordPressCopyDumpStatement {
		t.Fatalf("the Panel helper's copier dumps with a statement limit of %s", got)
	}
	b := newCopyBench(t)
	var dumped []string
	b.s.wordPressCopies.(*siteCopier).e.run = func(ctx context.Context, c backupCommand) ([]byte, int, error) {
		if c.path == mariadbDumpPath {
			dumped = c.args
			return []byte("mariadb-dump: Couldn't execute 'SELECT /*!40001 SQL_NO_CACHE */ `ID` FROM `wp_posts`': Query execution was interrupted (max_statement_time exceeded) (1969)\n"), 2, nil
		}
		if c.path == tarPath || c.path == duPath || c.path == lsPath {
			c.uid, c.gid = 0, 0
			return runBackupCommand(ctx, c)
		}
		return b.tools.run(ctx, c)
	}
	_, err := b.s.copyWordPress(context.Background(), b.to.ID, b.input(), "test operator")
	var failed *WordPressCopyError
	if !errors.As(err, &failed) || failed.Reason != CopySlowDump || !strings.Contains(failed.Detail, "wp_posts") {
		t.Fatalf("%v %+v", err, failed)
	}
	if at := slices.Index(dumped, "--max-statement-time=600"); at < 0 || at > slices.Index(dumped, "--") || !strings.HasPrefix(dumped[0], "--defaults-file=") {
		t.Errorf("mariadb-dump %v", dumped)
	}
	if left, err := b.s.leftovers(); err != nil || len(left) != 0 || len(b.s.installing) != 0 {
		t.Errorf("it leaves %v and holds %v", left, b.s.installing)
	}
	// An export's dump keeps no statement limit.
	if args := exportDumpArgs("/x.cnf", "db", 0); slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "--max-statement-time") }) {
		t.Errorf("export dump: %v", args)
	}
}

func testSocketClient(socket string) WordPressCopyService {
	h := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	return &client{configured: true, http: h, slow: h, long: h}
}

// The steps end when the caller is gone, and not before: the server's limits
// on a request do not count for them.
func TestWordPressCopyOverTheSocket(t *testing.T) {
	b := newCopyBench(t)
	dir := t.TempDir()
	socket := filepath.Join(dir, "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler(b.s), ReadTimeout: 100 * time.Millisecond, WriteTimeout: 100 * time.Millisecond}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	c := testSocketClient(socket)
	check, err := c.CheckWordPressCopy(context.Background(), b.from.ID, WordPressCopyCheckInput{b.from.Revision}, "test operator")
	if err != nil || check.Version != "6.9.1" || check.DatabaseBytes != 4096 || check.FilesBytes == 0 || check.NeedBytes != check.FilesBytes+2*4096 {
		t.Fatalf("check: %+v %v", check, err)
	}
	gate := make(chan struct{})
	var once sync.Once
	b.before = func(_ record, path string, _ []string) {
		if path == tarPath {
			once.Do(func() { close(gate); time.Sleep(400 * time.Millisecond) })
		}
	}
	got, err := c.CopyWordPress(context.Background(), b.to.ID, b.input(), "test operator")
	if err != nil || len(got.Replaced) != 2 {
		t.Fatalf("copy: %+v %v", got, err)
	}
	// Into a website that is not empty now: the refusal keeps its reason.
	in := b.input()
	in.ExpectedRevision = got.Revision
	if _, err := c.CopyWordPress(context.Background(), b.to.ID, in, "test operator"); copyReason(err) != CopyNotEmpty {
		t.Fatalf("second copy: %v", err)
	}
	// A caller that goes away ends the copy.
	b2 := newCopyBench(t)
	l2, err := net.Listen("unix", socket+"2")
	if err != nil {
		t.Fatal(err)
	}
	server2 := &http.Server{Handler: handler(b2.s), ReadTimeout: time.Second, WriteTimeout: time.Second}
	go server2.Serve(l2)
	t.Cleanup(func() { server2.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	b2.before = func(_ record, path string, args []string) {
		if path == tarPath {
			cancel()
			time.Sleep(200 * time.Millisecond)
		}
	}
	if _, err := testSocketClient(socket+"2").CopyWordPress(ctx, b2.to.ID, b2.input(), "test operator"); err == nil {
		t.Fatal("a copy nobody waits for ended well")
	}
	for range 100 {
		b2.s.mu.Lock()
		busy := len(b2.s.installing)
		b2.s.mu.Unlock()
		if busy == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the copy runs on without its caller")
}

func TestWordPressCopyNames(t *testing.T) {
	got := wordPressCopyNames([]string{"www.fixture.test", "fixture.shop"}, []string{"https://FIXTURE.test/blog", "not an address", "http://127.0.0.1"}, "fixture.shop.test.net")
	if want := []string{"fixture.shop", "www.fixture.shop", "www.fixture.test", "fixture.test"}; !slices.Equal(got, want) {
		t.Errorf("names: %v, want %v", got, want)
	}
	// No pass finds what an earlier one wrote.
	text := `https://www.fixture.test/a http://fixture.shop/b "https:\/\/fixture.test\/c" ?u=https%3A%2F%2Ffixture.test%2Fd /home/shop/x`
	for _, p := range wordPressCopyPasses(got, "fixture.shop.test.net", true, "/home/shop", "/home/copy") {
		text = strings.ReplaceAll(text, p.from, p.to)
	}
	if want := `https://fixture.shop.test.net/a https://fixture.shop.test.net/b "https:\/\/fixture.shop.test.net\/c" ?u=https%3A%2F%2Ffixture.shop.test.net%2Fd /home/copy/x`; text != want {
		t.Errorf("after all passes:\n%s\nwant\n%s", text, want)
	}
}

// A move's folders that ask for the old server's password cannot be set again
// on the copy, so the copy would show what they close.
func TestCopyRefusesAMovedPassword(t *testing.T) {
	b := newCopyBench(t)
	b.s.installing = map[string]bool{b.from.ID: true}
	folders, files := protectionFolders(siteName(b.from.ID), []htaccess.FolderRule{{Path: "/members/", File: "public_html/members/.htaccess", Hosts: htaccess.Hosts{Kind: htaccess.HostsAll}, Realm: &htaccess.Realm{Name: "Members", UserFile: "/home/old/.htpasswd"}}})
	users := map[string][]byte{}
	for path := range files {
		users[path] = []byte("ada:$2y$10$abcdefghijklmnopqrstuuJ5Gv0fUQ9c1mYx9Z1x9x9x9x9x9x9x9\n")
	}
	if err := b.s.setSiteFolders(context.Background(), b.from.ID, SiteProtection{Folders: folders, Users: users}, "test operator", "Move"); err != nil {
		t.Fatal(err)
	}
	b.s.installing = nil
	b.from = recordFor(t, b.s, b.from.ID).Account
	if _, err := b.s.checkWordPressCopy(context.Background(), b.from.ID, WordPressCopyCheckInput{b.from.Revision}, "test operator"); copyReason(err) != CopyPasswords {
		t.Fatal(err)
	}
}
