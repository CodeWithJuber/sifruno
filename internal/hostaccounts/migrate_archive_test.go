package hostaccounts

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/sitemodel"
)

// fixtureArchive is a synthetic cpmove-fixtureacct.tar.gz, in the layout
// cPanel's "Backup Tarball Contents" page describes, for the store's
// fixture account and domain.
func fixtureArchive(t *testing.T, top string, extra map[string]string) []byte {
	t.Helper()
	return fixtureArchiveLinks(t, top, extra, nil)
}

// noFile, as an extra file's content, leaves that file of the fixture out.
const noFile = "\x00"

// fixtureArchiveLinks is fixtureArchive with links (name to text) after
// its files.
func fixtureArchiveLinks(t *testing.T, top string, extra, links map[string]string) []byte {
	t.Helper()
	hash := "*" + strings.Repeat("AB", 20)
	files := map[string]string{
		"cp/fixtureacct":                "DNS=fixture.test\nUSER=fixtureacct\n",
		"userdata/main":                 "---\nmain_domain: fixture.test\nparked_domains: []\nsub_domains: []\n",
		"userdata/fixture.test":         "---\ndocumentroot: /home/fixtureacct/public_html\nhomedir: /home/fixtureacct\nphpversion: ea-php82\nserveralias: www.fixture.test\nservername: fixture.test\n",
		"cron/fixtureacct":              "*/5 * * * * php /home/fixtureacct/public_html/wp-cron.php\n",
		"mysql.sql":                     "GRANT USAGE ON *.* TO 'fixtureacct_wpu'@'localhost' IDENTIFIED BY PASSWORD '" + hash + "';\nGRANT ALL PRIVILEGES ON `fixtureacct\\_wp`.* TO 'fixtureacct_wpu'@'localhost';\n",
		"mysql/fixtureacct_wp.sql":      "CREATE TABLE t (id int);\n",
		"homedir/public_html/index.php": "<?php echo 1;\n",
		"dnszones/fixture.test.db":      "mail IN A 192.0.2.10\n",
		"homedir/mail/inbox":            "stays\n",
	}
	for k, v := range extra {
		files[k] = v
		if v == noFile {
			delete(files, k)
		}
	}
	names := make([]string, 0, len(files))
	for k := range files {
		names = append(names, k)
	}
	slices.Sort(names)
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	tw := tar.NewWriter(z)
	for _, name := range names {
		if err := tw.WriteHeader(&tar.Header{Name: top + "/" + name, Mode: 0644, Size: int64(len(files[name])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	names = names[:0]
	for k := range links {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, name := range names {
		if err := tw.WriteHeader(&tar.Header{Name: top + "/" + name, Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: links[name]}); err != nil {
			t.Fatal(err)
		}
	}
	if tw.Close() != nil || z.Close() != nil {
		t.Fatal("archive")
	}
	return b.Bytes()
}

func openArchive(t *testing.T, s *store, data []byte) (Migration, error) {
	t.Helper()
	return s.openArchiveMigration(context.Background(), MigrationArchiveInput{Size: int64(len(data)), Reason: "Move a website here"}, bytes.NewReader(data), "test operator")
}

// A state of the broker that was put back (sifruno-rollback) can name a backup
// file that no copy of the state has. That migration has ended.
func TestArchiveRecordWithoutItsFile(t *testing.T) {
	s, f, _ := migrateStore(t)
	data := fixtureArchive(t, "cpmove-fixtureacct", nil)
	gone, err := openArchive(t, s, data)
	if err != nil {
		t.Fatal(err)
	}
	here, err := openArchive(t, s, data)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	delete(f.folders, gone.ID)
	f.mu.Unlock()
	if err := s.sweepMigrations(context.Background(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if items, err := s.migrationRecords(); err != nil || len(items) != 1 || items[0].ID != here.ID {
		t.Fatalf("%+v %v", items, err)
	}
}

func TestArchiveMigrationMovesTheBackupsAccount(t *testing.T) {
	s, f, _ := migrateStore(t)
	ctx := context.Background()
	m, err := openArchive(t, s, fixtureArchive(t, "cpmove-fixtureacct", nil))
	if err != nil {
		t.Fatal(err)
	}
	if m.Via != ViaArchive || m.Archive == nil || m.Archive.User != "fixtureacct" || m.Archive.Domain != "fixture.test" || !slices.Equal(m.Archive.Databases, []string{"fixtureacct_wp"}) || m.Host != "" || m.InstallCommand != "" || !m.Archive.WWW {
		t.Fatalf("migration = %+v", m)
	}
	if !strings.Contains(notCarried(m), "mail: Email accounts") {
		t.Fatalf("not carried = %s", notCarried(m))
	}
	accounts, err := s.migrationAccounts(ctx, m.ID)
	if err != nil || len(accounts) != 1 || accounts[0].User != "fixtureacct" || accounts[0].PHPSource != "ea-php82" || m.Archive.PHPSource != "ea-php82" {
		t.Fatalf("accounts = %+v, %v", accounts, err)
	}
	plan, err := s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "fixtureacct", Reason: "x"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Domain != "fixture.test" || plan.PHPSource != "ea-php82" || !plan.WWW || plan.Tier != "native" || len(plan.Cron) != 1 || len(plan.Users) != 1 || plan.Users[0].Hash == "" ||
		len(plan.Databases) != 1 || !slices.Equal(plan.Databases[0].Users, []string{"fixtureacct_wpu"}) || len(plan.NotCarried) == 0 {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.DNSZone != "mail IN A 192.0.2.10\n" || !strings.Contains(notCarried(m), "info: "+cpsource.ZoneKept) || strings.Contains(notCarried(m), "192.0.2.10") {
		t.Fatalf("zone = %q\n%s", plan.DNSZone, notCarried(m))
	}
	// No command ran on any server.
	if len(f.commands) != 0 {
		t.Fatalf("commands = %v", f.commands)
	}
	var failed *MigrationError
	if _, err := s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "otheracct", Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "account_missing" {
		t.Fatalf("another account: %v", err)
	}
	a := createFixture(t, s)
	got, err := s.migrateFiles(ctx, a.ID, MigrateFilesInput{Migration: m.ID, ExpectedRevision: a.Revision, Reason: "x"}, "test operator")
	if err != nil || !got.WordPress || !slices.Equal(f.files, []string{"/home/fixtureacct -> fixtureacct"}) {
		t.Fatalf("files: %+v %v %v", got, err, f.files)
	}
	if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: "fixtureacct_wp", ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.migrateDatabase(ctx, a.ID, MigrateDatabaseInput{Migration: m.ID, Database: "fixtureacct_shop", ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "database" {
		t.Fatalf("a database the file does not hold: %v", err)
	}
	other := createFixtureNamed(t, s, "otheracct", "fixture.test.example")
	if _, err = s.migrateFiles(ctx, other.ID, MigrateFilesInput{Migration: m.ID, ExpectedRevision: other.Revision, Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "source" {
		t.Fatalf("another account: %v", err)
	}
	// WHM answers are refused for a backup file's move.
	if _, err = s.migrateFiles(ctx, a.ID, MigrateFilesInput{Migration: m.ID, ExpectedRevision: a.Revision, CPanel: &CPanelAnswers{}, Reason: "x"}, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cPanel answers: %v", err)
	}
	done, err := s.finishMigration(ctx, m.ID, MigrationFinishInput{Reason: "x"}, "test operator")
	if err != nil || !done.RemovedFromSource || f.folders[m.ID] {
		t.Fatalf("finish = %+v, %v; folder kept %v", done, err, f.folders[m.ID])
	}
	if stale, _ := s.staleKeys(); len(stale) != 0 {
		t.Fatalf("a backup file left a stale key line: %+v", stale)
	}
}

func notCarried(m Migration) string {
	var lines []string
	for _, item := range m.Archive.NotCarried {
		lines = append(lines, item.Part+": "+item.Text)
	}
	return strings.Join(lines, "\n")
}

func TestArchiveMigrationRefusesWhatItCannotUse(t *testing.T) {
	s, f, _ := migrateStore(t)
	cases := map[string][]byte{
		"not cPanel":          fixtureArchive(t, "site", map[string]string{"cp/fixtureacct": ""}),
		"outside public_html": fixtureArchive(t, "cpmove-fixtureacct", map[string]string{"userdata/fixture.test": "documentroot: /home/fixtureacct/www/site\nhomedir: /home/fixtureacct\n"}),
		"truncated":           fixtureArchive(t, "cpmove-fixtureacct", nil)[:200],
	}
	for name, data := range cases {
		var failed *MigrationError
		if _, err := openArchive(t, s, data); !errors.As(err, &failed) || (failed.Step != "archive" && failed.Step != "source") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(f.folders) != 0 {
		t.Fatalf("a refused file kept its folder: %v", f.folders)
	}
	if _, err := s.openArchiveMigration(context.Background(), MigrationArchiveInput{Size: maxArchiveBytes + 1, Reason: "x"}, strings.NewReader(""), "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("too big: %v", err)
	}
}

func TestArchiveUploadRoute(t *testing.T) {
	s, _, _ := migrateStore(t)
	data := fixtureArchive(t, "cpmove-fixtureacct", nil)
	head, _ := json.Marshal(map[string]any{"input": map[string]any{"size": len(data), "reason": "Move a website here"}, "actor": "test operator"})
	body := append(append(head, '\n'), data...)
	req := httptest.NewRequest("POST", "http://unix/v1/migrations/archive", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/octet-stream")
	rec := httptest.NewRecorder()
	handler(s).ServeHTTP(rec, req)
	var m Migration
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &m) != nil || m.Archive == nil || m.Archive.User != "fixtureacct" {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	// A size that does not match the body is refused before anything is kept.
	req = httptest.NewRequest("POST", "http://unix/v1/migrations/archive", bytes.NewReader(body[:len(body)-1]))
	req.Header.Set("Content-Type", "application/octet-stream")
	rec = httptest.NewRecorder()
	handler(s).ServeHTTP(rec, req)
	if rec.Code == 200 {
		t.Fatalf("a short body was accepted: %s", rec.Body.String())
	}
}

// A Sifruno site's backup file names its www. alias as a parked domain: the
// move takes it as the site's www form, as from WHM or SSH, so the summary
// says the site answers for it and the move names its DNS record, instead
// of listing it as another domain that does not move.
func TestArchiveMigrationKeepsTheWWWForm(t *testing.T) {
	s, _, _ := migrateStore(t)
	m, err := openArchive(t, s, fixtureArchive(t, "cpmove-fixtureacct", map[string]string{
		"userdata/main":         "---\nmain_domain: fixture.test\nparked_domains:\n  - www.fixture.test\nsub_domains: []\n",
		"userdata/fixture.test": "---\ndocumentroot: /home/fixtureacct/public_html\nhomedir: /home/fixtureacct\nphpversion: ea-php82\nservername: fixture.test\n",
	}))
	if err != nil || !m.Archive.WWW {
		t.Fatalf("upload: %+v %v", m.Archive, err)
	}
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "fixtureacct", Reason: "x"}, "test operator")
	if err != nil || !plan.WWW || len(plan.Aliases) != 0 {
		t.Fatalf("plan: www %v aliases %v, %v", plan.WWW, plan.Aliases, err)
	}
}

// cloudLinuxLinks are an app's folders as CloudLinux's Python and Node.js
// selectors make them in a home: absolute links to /opt/alt, a link whose
// own text stays inside but leads there through another, and one that
// stays inside the home.
var cloudLinuxLinks = map[string]string{
	"virtualenv/app/3.9/bin/python":  "/opt/alt/python39/bin/python3.9",
	"virtualenv/app/3.9/bin/python3": "python",
	"virtualenv/app/3.9/lib64":       "lib",
	"nodevenv/app/14/bin/node":       "/opt/alt/alt-nodejs14/root/usr/bin/node",
}

// linksOf reads a backup file with these extra files and links as both
// steps read it, and applies the move's link rule: the seam's interface.
func linksOf(t *testing.T, extra, links map[string]string) (map[string]bool, error) {
	t.Helper()
	a, err := cpmove.Read(context.Background(), bytes.NewReader(fixtureArchiveLinks(t, "cpmove-fixtureacct", extra, links)), cpmove.DefaultLimits(), discardArchive{})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := archiveLinks(a.Links, "/home/fixtureacct", fromBackupFile)
	return moved.carried, err
}

// The move's one rule for a backup file's links, through the interface
// the plan and the files step both call: a link that stays inside the home
// moves as a link; anything else stops the move, naming the link, where it
// leads and what to do on the old server.
func TestArchiveLinksRule(t *testing.T) {
	carried, err := linksOf(t, map[string]string{"homedir/public_html/assets/img/logo.png": "png", "homedir/notes.txt": "n", "homedir/public_html/staff/.htaccess": "Require all denied\n"}, map[string]string{
		"homedir/public_html/images":   "assets/img",   // a folder, nothing behind it to convert
		"homedir/public_html/home.php": "index.php",    // a file
		"homedir/public_html/notes":    "../notes.txt", // a file outside public_html, in the home
		"homedir/data":                 "public_html/assets",
		"homedir/team":                 "public_html/staff", // rules behind it, but the web does not reach it here
	})
	if err != nil || len(carried) != 3 || !carried["images"] || !carried["home.php"] || !carried["notes"] {
		t.Fatalf("safe links: carried %v, %v", carried, err)
	}
	for name, c := range map[string]struct {
		extra, links map[string]string
		want         []string
	}{
		"a link to /etc": {nil, map[string]string{"homedir/public_html/etc": "/etc"},
			[]string{"The link public_html/etc leads to /etc, outside the account's home", "On the old server, replace the link with what it leads to or remove it, then make a new backup file."}},
		"a link chain": {nil, map[string]string{"homedir/public_html/a": "b", "homedir/public_html/b": "c", "homedir/public_html/c": "/etc"},
			[]string{"The link public_html/a leads to b, outside the account's home", "Also: public_html/b, public_html/c."}},
		"a link to a parent": {nil, map[string]string{"homedir/public_html/up": "../.."},
			[]string{"The link public_html/up leads to ../.., outside the account's home"}},
		// Its text stays in the home, but data/root leads to the home
		// itself, so the last ".." leaves it.
		"a parent through a link": {nil, map[string]string{"homedir/data/root": "..", "homedir/public_html/escape": "../data/root/.."},
			[]string{"The link public_html/escape leads to ../data/root/.., outside the account's home"}},
		"a dangling link": {nil, map[string]string{"homedir/public_html/gone": "missing.txt"},
			[]string{"The link public_html/gone leads to missing.txt, which the backup file does not hold or this move leaves out"}},
		"into mail": {nil, map[string]string{"homedir/public_html/inbox": "../mail/inbox"},
			[]string{"public_html/inbox leads to ../mail/inbox, which the backup file does not hold or this move leaves out (mail"}},
		"a loop": {nil, map[string]string{"homedir/public_html/l1": "l2", "homedir/public_html/l2": "l1"},
			[]string{"The link public_html/l1 leads round a loop of links"}},
		"rules behind it": {map[string]string{"homedir/public_html/staff/.htaccess": "Require all denied\n"}, map[string]string{"homedir/public_html/team": "staff"},
			[]string{"The link public_html/team leads to the folder public_html/staff, which holds .htaccess files or links to folders"}},
		"public_html": {map[string]string{"homedir/public_html/index.php": noFile, "homedir/site/index.php": "<?php echo 1;\n"}, map[string]string{"homedir/public_html": "site"},
			[]string{"public_html is itself a link (to site)", "put the site's files in public_html itself"}},
		"the old home's path": {nil, map[string]string{"homedir/public_html/storage": "/home/fixtureacct/app/storage"},
			[]string{"public_html/storage", "write it relative to the link's own folder"}},
		"a hostile name": {nil, map[string]string{"homedir/public_html/a\nb\x1b[31m": "/etc"},
			[]string{"The link public_html/a?b?[31m leads to /etc"}},
	} {
		_, err := linksOf(t, c.extra, c.links)
		var failed *MigrationError
		if !errors.As(err, &failed) || failed.Step != "source" {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(failed.Detail, w) {
				t.Errorf("%s: %q lacks %q", name, failed.Detail, w)
			}
		}
		if len(failed.Detail) > 512 || strings.ContainsAny(failed.Detail, "\n\x1b") {
			t.Errorf("%s: %d bytes: %q", name, len(failed.Detail), failed.Detail)
		}
	}
	// The first is explained; the others are named, as many as the panel
	// shows.
	many := map[string]string{}
	for i := range 30 {
		many["homedir/public_html/"+strings.Repeat("x", 60)+strconv.Itoa(100+i)] = "/etc"
	}
	_, err = linksOf(t, nil, many)
	var failed *MigrationError
	if !errors.As(err, &failed) || !strings.Contains(failed.Detail, "x100 leads to /etc") || !strings.Contains(failed.Detail, "x101") || !strings.Contains(failed.Detail, " more.") || len(failed.Detail) > 512 {
		t.Fatalf("many: %d %q", len(failed.Detail), failed.Detail)
	}
	// The longest first refusal, with others after it, still fits whole:
	// the panel keeps a detail's last 512 bytes, so a longer one would lose
	// the link's name.
	long := strings.Repeat("y", 200)
	many = map[string]string{"homedir/public_html/a" + long: "/home/fixtureacct/" + long}
	for i := range 3 {
		many["homedir/public_html/b"+long+strconv.Itoa(i)] = "/etc/" + long
	}
	_, err = linksOf(t, nil, many)
	if !errors.As(err, &failed) || len(failed.Detail) > 512 || !strings.HasPrefix(failed.Detail, "The link public_html/ayyy") || !strings.Contains(failed.Detail, "write it relative") || !strings.Contains(failed.Detail, "3 more") {
		t.Fatalf("longest: %d %q", len(failed.Detail), failed.Detail)
	}
	// From an old server the words say so, and fit as well.
	a, err := cpmove.Read(context.Background(), bytes.NewReader(fixtureArchiveLinks(t, "cpmove-fixtureacct", nil, many)), cpmove.DefaultLimits(), discardArchive{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = archiveLinks(a.Links, "/home/fixtureacct", fromOldServer)
	if !errors.As(err, &failed) || len(failed.Detail) > 512 || !strings.Contains(failed.Detail, "then move the website again.") || !strings.Contains(failed.Detail, "3 more") {
		t.Fatalf("longest from an old server: %d %q", len(failed.Detail), failed.Detail)
	}
	many = map[string]string{"homedir/public_html/" + long + "/a": "/home/fixtureacct/" + long + "x"}
	for i := range 40 {
		many["homedir/public_html/"+long+"/b"+strconv.Itoa(i)] = "/etc"
	}
	a, err = cpmove.Read(context.Background(), bytes.NewReader(fixtureArchiveLinks(t, "cpmove-fixtureacct", nil, many)), cpmove.DefaultLimits(), discardArchive{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = archiveLinks(a.Links, "/home/fixtureacct", fromOldServer)
	if !errors.As(err, &failed) || len(failed.Detail) > 512 || !strings.HasSuffix(failed.Detail, " The old server's home folder has 40 more links like it.") {
		t.Fatalf("none named after the first: %d %q", len(failed.Detail), failed.Detail)
	}
	// Another Linux server's words are longer, and a website's folder may
	// hold a hundred thousand links and more: the longest first refusal
	// and the count still fit.
	links := []cpmove.Link{{Name: "public_html/" + long + "/a", Target: "/var/www/blog/" + long, Problem: cpmove.LinkOutside}}
	for range 100_000 {
		links = append(links, cpmove.Link{Name: "public_html/" + long + "/b", Target: "/etc", Problem: cpmove.LinkOutside})
	}
	_, err = archiveLinks(links, "/var/www/blog", fromServerSite)
	if !errors.As(err, &failed) || len(failed.Detail) > 512 || !strings.Contains(failed.Detail, "It names that folder by its full path") || !strings.HasSuffix(failed.Detail, " The website's folder has 100000 more links like it.") {
		t.Fatalf("from another Linux server: %d %q", len(failed.Detail), failed.Detail)
	}
}

// A .htaccess above the website that is a link out of the home is not left
// out as an app's link is: its rules were the website's, and nothing here
// could read them, so the move says so and stops.
func TestLinkRuleRefusesRulesAboveTheWebsite(t *testing.T) {
	outside := func(names ...string) []cpmove.Link {
		var links []cpmove.Link
		for _, name := range names {
			links = append(links, cpmove.Link{Name: name, Target: "/etc/shared/rules", Problem: cpmove.LinkOutside})
		}
		return links
	}
	directAdmin := fromBackupFile.of(migrationRecord{Archive: &MigrationArchive{Panel: PanelDirectAdmin, Domain: "fixture.test"}})
	for _, c := range []struct {
		from linkSource
		name string
	}{{fromBackupFile, ".htaccess"}, {fromOldServer, ".htaccess"}, {directAdmin, ".htaccess"}, {directAdmin, "domains/.htaccess"}, {directAdmin, "domains/fixture.test/.htaccess"}} {
		_, err := archiveLinks(outside("nodevenv/app/14/bin/node", c.name), "/home/fixtureacct", c.from)
		var failed *MigrationError
		if !errors.As(err, &failed) || failed.Step != "source" || !strings.Contains(failed.Detail, "The link "+c.name+" leads to /etc/shared/rules") ||
			!strings.Contains(failed.Detail, "public_html/.htaccess") || !strings.HasSuffix(failed.Detail, "then "+c.from.again+".") {
			t.Errorf("%s from %s: %v", c.name, c.from.holds, err)
		}
	}
	// Rules that were never the website's are left out as any other link.
	for _, from := range []linkSource{fromBackupFile, directAdmin} {
		names := []string{"domains/other.example/.htaccess", "old/.htaccess"}
		if moved, err := archiveLinks(outside(names...), "/home/fixtureacct", from); err != nil || !slices.Equal(moved.leftOut, names) {
			t.Errorf("other rules: %+v %v", moved, err)
		}
	}
	long := cpmove.Link{Name: ".htaccess", Target: strings.Repeat("t", 200), Problem: cpmove.LinkOutside}
	if _, err := archiveLinks([]cpmove.Link{long}, "/home/fixtureacct", fromOldServer); err == nil || len(err.(*MigrationError).Detail) > 446 {
		t.Errorf("a long target: %v", err)
	}
}

// An app's links outside public_html that lead out of the home (CloudLinux's
// virtualenv/ and nodevenv/ folders, full of links to /opt/alt) are left
// out, by every Source: the rule does not refuse the home for them, names
// them in one note that says to set the app up again here, and keeps them
// out of what it carries. Inside public_html such a link is still refused.
func TestLinkRuleLeavesOutAppLinks(t *testing.T) {
	links := map[string]string{"homedir/public_html/images": "assets/img"}
	for name, target := range cloudLinuxLinks {
		links["homedir/"+name] = target
	}
	extra := map[string]string{"homedir/public_html/assets/img/logo.png": "png", "homedir/virtualenv/app/3.9/lib/site.py": "x"}
	a, err := cpmove.Read(context.Background(), bytes.NewReader(fixtureArchiveLinks(t, "cpmove-fixtureacct", extra, links)), cpmove.DefaultLimits(), discardArchive{})
	if err != nil {
		t.Fatal(err)
	}
	for _, from := range []linkSource{fromBackupFile, fromOldServer} {
		moved, err := archiveLinks(a.Links, "/home/fixtureacct", from)
		if err != nil || len(moved.carried) != 1 || !moved.carried["images"] ||
			!slices.Equal(moved.leftOut, []string{"nodevenv/app/14/bin/node", "virtualenv/app/3.9/bin/python", "virtualenv/app/3.9/bin/python3"}) {
			t.Fatalf("%s: %+v %v", from.holds, moved, err)
		}
		items := moved.notCarried([]sitemodel.Item{})
		if len(items) != 1 || items[0].Part != "files" || items[0].Text != "The move leaves out 3 link(s) outside public_html: nodevenv/app/14/bin/node, virtualenv/app/3.9/bin/python, virtualenv/app/3.9/bin/python3. "+
			"Each names a place outside the account's home, or the old home by its full path, as the links of an app set up with CloudLinux's Python or Node.js selector do (to /opt/alt); a copy would not keep working here. Set that app up again on this server once the website is here." {
			t.Fatalf("%s: note %+v", from.holds, items)
		}
	}
	links["homedir/public_html/py"] = "/opt/alt/python39/bin/python3.9"
	if _, err := linksOf(t, extra, links); err == nil || !strings.Contains(err.(*MigrationError).Detail, "The link public_html/py leads to /opt/alt/python39/bin/python3.9, outside the account's home") {
		t.Fatalf("inside public_html: %v", err)
	}
	// Many: as many named as one note holds, then how many more.
	var moved movedLinks
	for i := range 500 {
		moved.leftOut = append(moved.leftOut, "nodevenv/"+strings.Repeat("n", 70)+"/"+strconv.Itoa(i))
	}
	items := moved.notCarried(nil)
	if len(items) != 1 || len(items[0].Text) > 1024 || !strings.Contains(items[0].Text, "nodevenv/nnn") || !strings.Contains(items[0].Text, " more. Each names a place outside") {
		t.Fatalf("many: %d %q", len(items[0].Text), items[0].Text)
	}
	// A full list of what does not move keeps its bound.
	full := make([]sitemodel.Item, sitemodel.MaxNotCarried)
	if got := moved.notCarried(full); len(got) != sitemodel.MaxNotCarried {
		t.Fatalf("a full list grew to %d", len(got))
	}
}

// A backup file's summary names the app links the move leaves out, and its
// plan carries the same note into the move's notes; nothing refuses it.
func TestArchiveSummaryNamesTheLinksLeftOut(t *testing.T) {
	s, _, _ := migrateStore(t)
	links := map[string]string{}
	for name, target := range cloudLinuxLinks {
		links["homedir/"+name] = target
	}
	m, err := openArchive(t, s, fixtureArchiveLinks(t, "cpmove-fixtureacct", map[string]string{"homedir/virtualenv/app/3.9/lib/site.py": "x"}, links))
	if err != nil {
		t.Fatal(err)
	}
	const note = "files: The move leaves out 3 link(s) outside public_html: nodevenv/app/14/bin/node, virtualenv/app/3.9/bin/python, virtualenv/app/3.9/bin/python3. Each names a place outside the account's home"
	if !strings.Contains(notCarried(m), note) {
		t.Fatalf("summary: %s", notCarried(m))
	}
	plan, err := s.planMigration(context.Background(), m.ID, MigrationPlanInput{Username: "fixtureacct", Reason: "x"}, "test operator")
	if err != nil || !slices.ContainsFunc(plan.NotCarried, func(i sitemodel.Item) bool { return strings.HasPrefix(i.Part+": "+i.Text, note) }) {
		t.Fatalf("plan: %+v %v", plan.NotCarried, err)
	}
}

// A backup file's link that leaves the home stops the move at its plan,
// naming it, before any account, site or file is made; a link inside the
// home does not.
func TestArchivePlanRefusesALinkOutTheHome(t *testing.T) {
	s, f, _ := migrateStore(t)
	ctx := context.Background()
	m, err := openArchive(t, s, fixtureArchiveLinks(t, "cpmove-fixtureacct", map[string]string{"homedir/public_html/assets/img/logo.png": "png"},
		map[string]string{"homedir/public_html/images": "assets/img", "homedir/public_html/etc": "/etc"}))
	if err != nil {
		t.Fatal(err)
	}
	// The summary does not say the link stays behind: the move refuses it.
	if strings.Contains(notCarried(m), "link") {
		t.Fatalf("not carried = %s", notCarried(m))
	}
	var failed *MigrationError
	if _, err := s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "fixtureacct", Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "source" || !strings.Contains(failed.Detail, "public_html/etc leads to /etc") || strings.Contains(failed.Detail, "images") {
		t.Fatalf("plan: %v %+v", err, failed)
	}
	if len(f.files) != 0 || len(f.commands) != 0 {
		t.Fatalf("something ran: files %v commands %v", f.files, f.commands)
	}
	// Without it, the folder link moves.
	m, err = openArchive(t, s, fixtureArchiveLinks(t, "cpmove-fixtureacct", map[string]string{"homedir/public_html/assets/img/logo.png": "png"},
		map[string]string{"homedir/public_html/images": "assets/img"}))
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := s.planMigration(ctx, m.ID, MigrationPlanInput{Username: "fixtureacct", Reason: "x"}, "test operator"); err != nil || plan.Tier != "native" {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	// A file that makes a name both a folder of entries and a link is
	// refused when it is read, naming the link.
	_, err = openArchive(t, s, fixtureArchiveLinks(t, "cpmove-fixtureacct", map[string]string{"homedir/public_html/x/through": "y"},
		map[string]string{"homedir/public_html/x": "/etc"}))
	if !errors.As(err, &failed) || failed.Step != "archive" || !strings.Contains(failed.Detail, "public_html/x") {
		t.Fatalf("an entry below a link: %v %+v", err, failed)
	}
}
