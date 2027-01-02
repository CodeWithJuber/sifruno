//go:build linux

package hostaccounts

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func testExporter(t *testing.T) (*exporter, *fakeTools, record) {
	t.Helper()
	e, tools, _ := testEngine(t)
	base := filepath.Dir(e.dir)
	x := &exporter{dir: base + "/export", e: e, tlsDir: base + "/tls", tools: func() error { return nil },
		// Not root: every entry counts as the site user's, except one named
		// root-owned.
		uidOf: func(info fs.FileInfo) (int, bool) {
			if info.Name() == "root-owned" {
				return 0, true
			}
			return 20000, true
		}}
	x.prepare = func() error { return os.MkdirAll(x.dir, 0700) }
	r := engineRecord(base)
	r.Account.Domain = "fixture.test"
	r.Web = WebState{PHPVersion: "8.2", QuotaMiB: 200}
	for name, body := range map[string]string{
		"public_html/index.php":                           "<?php echo 'hi';",
		"public_html/wp-config.php":                       "<?php define('DB_NAME', 'fixtureacct_wp');",
		".ssh/authorized_keys":                            "ssh-ed25519 AAAA tenant",
		"public_html/root-owned":                          "not the site's",
		"public_html/cache/page.html":                     "<p>cached</p>",
		".sifruno-trash/1767312000-0123456789abcdef/data": "deleted",
	} {
		p := filepath.Join(r.Account.Home, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return x, tools, r
}

// archiveEntries reads the file's names and the text of its small files.
func archiveEntries(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(z)
	out := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(io.LimitReader(tr, 4096))
		out[h.Name] = string(b)
	}
}

func TestExporterWritesTheSiteAsACpanelBackup(t *testing.T) {
	x, tools, r := testExporter(t)
	ctx := context.Background()
	tools.dump = "CREATE TABLE `wp_posts` (`ID` bigint);\nINSERT INTO `wp_posts` VALUES (1);\n"
	job := exportJob{Record: r, Databases: []string{"fixtureacct_wp"}, Others: []string{"fixtureacct"}, Cron: []CronJob{{Schedule: "*/5 * * * *", Command: "php ~/public_html/wp-cron.php"}}, Aliases: []string{"alias.test"}, IncludeKey: true, Now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	l := backupLeftover{Op: strings.Repeat("b", 32), Users: map[string]string{"fixtureacct_wp": "sifruno_rst_0123456789abcdef"}}
	p := &exportProgress{}
	users, err := x.Dumps(ctx, job, l, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, n := p.read(); n != int64(len(tools.dump)) {
		t.Fatalf("dump progress: %d", n)
	}
	// The dump ran as the site's user with the temporary user's option
	// file; root made that user with read-only rights and dropped it.
	sql := strings.Join(tools.sql, "")
	if !strings.Contains(sql, "GRANT SELECT, LOCK TABLES ON `fixtureacct\\_wp`.* TO 'sifruno_rst_0123456789abcdef'@'localhost'") || !strings.Contains(sql, "DROP USER IF EXISTS 'sifruno_rst_0123456789abcdef'@'localhost'") || !strings.Contains(sql, "FROM mysql.db WHERE Host='localhost' AND User LIKE 'fixtureacct\\\\_%'") {
		t.Fatalf("root SQL:\n%s", sql)
	}
	if _, err := os.Stat(filepath.Join(x.e.stage, l.Op, "client-fixtureacct_wp.cnf")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the option file stayed: %v", err)
	}
	p.set(ExportStepFiles)
	size, cert, err := x.Archive(ctx, job, users, p)
	if err != nil {
		t.Fatal(err)
	}
	if cert {
		t.Fatal("a site with no certificate exported one")
	}
	file := filepath.Join(x.dir, r.Account.ID, "cpmove-fixtureacct.tar.gz")
	if info, err := os.Stat(file); err != nil || info.Size() != size || info.Mode().Perm() != 0600 {
		t.Fatalf("file: %v %v", info, err)
	}
	if _, n := p.read(); n != size {
		t.Fatalf("file progress: %d of %d", n, size)
	}
	got := archiveEntries(t, file)
	top := "cpmove-fixtureacct/"
	for name, want := range map[string]string{
		"homedir/public_html/index.php":     "<?php echo 'hi';",
		"homedir/public_html/wp-config.php": "<?php define('DB_NAME', 'fixtureacct_wp');",
		"mysql/fixtureacct_wp.sql":          tools.dump,
		"cron/fixtureacct":                  "*/5 * * * * php ~/public_html/wp-cron.php\n",
	} {
		if got[top+name] != want {
			t.Errorf("%s: %q", name, got[top+name])
		}
	}
	if !strings.Contains(got[top+"userdata/main"], "  - alias.test") || !strings.Contains(got[top+"userdata/fixture.test"], "phpversion: ea-php82") {
		t.Errorf("userdata: %q %q", got[top+"userdata/main"], got[top+"userdata/fixture.test"])
	}
	for name := range got {
		if strings.Contains(name, ".ssh") || strings.Contains(name, ".sifruno-trash") || strings.Contains(name, "root-owned") || strings.Contains(name, "apache_tls") {
			t.Errorf("%s should not be in the file", name)
		}
	}
	// The dumps are in the file now, and only the file stays.
	entries, _ := os.ReadDir(filepath.Join(x.dir, r.Account.ID))
	if len(entries) != 1 || entries[0].Name() != "cpmove-fixtureacct.tar.gz" {
		t.Fatalf("folder: %v", entries)
	}
	rc, n, err := x.Open(r.Account.ID, "cpmove-fixtureacct.tar.gz")
	if err != nil || n != size {
		t.Fatalf("open: %d %v", n, err)
	}
	rc.Close()
	if ids, _ := x.Folders(); !slices.Equal(ids, []string{r.Account.ID}) {
		t.Fatalf("folders: %v", ids)
	}
	if err := x.Remove(r.Account.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := x.Open(r.Account.ID, "cpmove-fixtureacct.tar.gz"); err == nil {
		t.Fatal("opened a removed file")
	}
}

func TestExporterStaysWithinTheDisk(t *testing.T) {
	x, tools, r := testExporter(t)
	ctx := context.Background()
	job := exportJob{Record: r, Now: time.Now()}
	// 2 GiB free of 10: under the margin, nothing is written.
	x.e.space = func(string) (uint64, uint64, uint64, error) { return 2 << 30, 10 << 30, 4096, nil }
	var failed *BackupError
	if _, _, err := x.Archive(ctx, job, nil, &exportProgress{}); !errors.As(err, &failed) || failed.Step != "space" {
		t.Fatalf("no room: %v", err)
	}
	// A little room: the file stops at it.
	x.e.space = func(string) (uint64, uint64, uint64, error) { return 2<<30 + 64, 10 << 30, 4096, nil }
	if _, _, err := x.Archive(ctx, job, nil, &exportProgress{}); !errors.As(err, &failed) || failed.Step != "space" {
		t.Fatalf("too little room: %v", err)
	}
	// A dump past the room stops too.
	tools.dump = strings.Repeat("x", 200)
	job.Databases = []string{"fixtureacct_wp"}
	l := backupLeftover{Op: strings.Repeat("c", 32), Users: map[string]string{"fixtureacct_wp": "sifruno_rst_0123456789abcdef"}}
	if _, err := x.Dumps(ctx, job, l, &exportProgress{}); !errors.As(err, &failed) || failed.Step != "space" {
		t.Fatalf("a dump past the room: %v", err)
	}
	// The temporary user is dropped also when its dump fails.
	if sql := strings.Join(tools.sql, ""); !strings.Contains(sql, "DROP USER IF EXISTS 'sifruno_rst_0123456789abcdef'@'localhost'") {
		t.Fatalf("root SQL:\n%s", sql)
	}
}

// The panel tells the admin that the service log says why the files could not
// be read, so it must.
func TestExporterLogsWhyTheFilesCouldNotBeRead(t *testing.T) {
	x, _, r := testExporter(t)
	logged := captureRecoveryLog(t)
	if err := os.RemoveAll(r.Account.Home); err != nil {
		t.Fatal(err)
	}
	var failed *BackupError
	if _, _, err := x.Archive(context.Background(), exportJob{Record: r, Now: time.Now()}, nil, &exportProgress{}); !errors.As(err, &failed) || failed.Step != "files" {
		t.Fatalf("no home: %v", err)
	}
	want := `sifruno broker: export: account=` + r.Account.ID + ` step="open the home folder" error="no such file or directory"` + "\n"
	if logged.String() != want {
		t.Fatalf("log: %q", logged.String())
	}
}
