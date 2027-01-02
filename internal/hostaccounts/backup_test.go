package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// An ed25519 public key in authorized_keys form (fixture key, public only).
const fixtureHostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"

func targetInput() BackupTargetInput {
	return BackupTargetInput{Host: "backup.example.test", Port: 22, User: "sifbackup", Path: "/srv/sifruno-backup/restic", KnownHosts: "# backup.example.test:22 SSH-2.0-OpenSSH_8.7\nbackup.example.test " + fixtureHostKey + "\n", Reason: "Set backup storage"}
}

func TestBackupTargetValidation(t *testing.T) {
	got, ok := validBackupTarget(targetInput(), "test operator")
	if !ok || !slices.Equal(got.HostKeys, []string{fixtureHostKey}) {
		t.Fatalf("a valid target was refused: %+v %v", got, ok)
	}
	for name, change := range map[string]func(*BackupTargetInput){
		"host starting with -":     func(in *BackupTargetInput) { in.Host = "-oProxyCommand=x" },
		"host with a space":        func(in *BackupTargetInput) { in.Host = "backup example" },
		"host in capitals":         func(in *BackupTargetInput) { in.Host = "Backup.example.test" },
		"unspecified address":      func(in *BackupTargetInput) { in.Host = "0.0.0.0" },
		"port 0":                   func(in *BackupTargetInput) { in.Port = 0 },
		"port too high":            func(in *BackupTargetInput) { in.Port = 70000 },
		"user starting with -":     func(in *BackupTargetInput) { in.User = "-l" },
		"user with a space":        func(in *BackupTargetInput) { in.User = "sif backup" },
		"relative path":            func(in *BackupTargetInput) { in.Path = "srv/restic" },
		"path with a space":        func(in *BackupTargetInput) { in.Path = "/srv/my backups" },
		"path with a quote":        func(in *BackupTargetInput) { in.Path = `/srv/"x"` },
		"path with ..":             func(in *BackupTargetInput) { in.Path = "/srv/../etc" },
		"path with a trailing /":   func(in *BackupTargetInput) { in.Path = "/srv/restic/" },
		"no host key":              func(in *BackupTargetInput) { in.KnownHosts = "# only a comment\n" },
		"host key of another host": func(in *BackupTargetInput) { in.KnownHosts = "other.example.test " + fixtureHostKey },
		"host key with options":    func(in *BackupTargetInput) { in.KnownHosts = "@cert-authority * " + fixtureHostKey },
		"broken host key": func(in *BackupTargetInput) {
			in.KnownHosts = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJ"
		},
		"unknown key type":           func(in *BackupTargetInput) { in.KnownHosts = "ssh-dss " + strings.Fields(fixtureHostKey)[1] },
		"the same key twice":         func(in *BackupTargetInput) { in.KnownHosts = fixtureHostKey + "\n" + fixtureHostKey },
		"carriage return":            func(in *BackupTargetInput) { in.KnownHosts = fixtureHostKey + "\r\n" },
		"reason with a line break":   func(in *BackupTargetInput) { in.Reason = "a\nb" },
		"IPv6 not in canonical form": func(in *BackupTargetInput) { in.Host = "0:0::1" },
	} {
		in := targetInput()
		change(&in)
		if _, ok := validBackupTarget(in, "test operator"); ok {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, accepted := range []string{fixtureHostKey, "[backup.example.test]:22 " + fixtureHostKey, "|1|c2FsdA==|aGFzaA== " + fixtureHostKey, "backup.example.test " + fixtureHostKey + " a comment"} {
		in := targetInput()
		in.KnownHosts = accepted
		if got, ok := validBackupTarget(in, "test operator"); !ok || got.HostKeys[0] != fixtureHostKey {
			t.Errorf("%q refused", accepted)
		}
	}
	in := targetInput()
	in.Host, in.Port, in.KnownHosts = "::1", 2222, "[::1]:2222 "+fixtureHostKey
	if _, ok := validBackupTarget(in, "test operator"); !ok {
		t.Error("an IPv6 target on another port was refused")
	}
}

// restic splits sftp.command on spaces and quotes and starts the result
// directly. The command must split back into exactly the arguments.
func TestSFTPCommandIsAnExactArgumentList(t *testing.T) {
	target, _ := validBackupTarget(targetInput(), "test operator")
	dir := "/var/lib/sifruno-broker/backup"
	want := []string{"/usr/bin/ssh", "-F", "/dev/null", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=/var/lib/sifruno-broker/backup/known_hosts", "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "HostKeyAlias=sifruno-backup-target", "-o", "UpdateHostKeys=no", "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
		"-o", "PasswordAuthentication=no", "-o", "KbdInteractiveAuthentication=no", "-o", "ForwardAgent=no", "-o", "ForwardX11=no",
		"-o", "ClearAllForwardings=yes", "-o", "ConnectTimeout=20", "-o", "ServerAliveInterval=30", "-o", "ServerAliveCountMax=4",
		"-i", "/var/lib/sifruno-broker/backup/ssh_key", "-p", "22", "-l", "sifbackup", "-s", "--", "backup.example.test", "sftp"}
	if got := sftpArgs(dir, "known_hosts", target); !slices.Equal(got, want) {
		t.Fatalf("ssh arguments:\n got %q\nwant %q", got, want)
	}
	command, ok := sshCommand(sftpArgs(dir, "known_hosts", target))
	if !ok || !slices.Equal(strings.Fields(command), want) || strings.ContainsAny(command, "\"'\\\t\n") {
		t.Fatalf("command %q does not split back into the arguments", command)
	}
	global, ok := resticGlobal(dir, "known_hosts.next", target)
	if !ok || !slices.Equal(global[:2], []string{"--repo", "sftp::/srv/sifruno-backup/restic"}) || global[2] != "--option" || !strings.HasPrefix(global[3], "sftp.command=/usr/bin/ssh ") || !strings.Contains(global[3], "UserKnownHostsFile="+dir+"/known_hosts.next ") {
		t.Fatalf("restic global arguments %q", global)
	}
	if _, ok := sshCommand(sftpArgs("/var/lib/my state/backup", "known_hosts", target)); ok {
		t.Fatal("a state folder with a space must be refused, since restic would split it")
	}
	for _, env := range resticEnv(dir, "password") {
		if strings.HasPrefix(env, "RESTIC_PASSWORD=") {
			t.Fatal("the password must reach restic as a file, never as a value")
		}
	}
	if !slices.Contains(resticEnv(dir, "password"), "RESTIC_PASSWORD_FILE="+dir+"/password") {
		t.Fatal("restic must read the root-only password file")
	}
}

func TestKnownHostsFileUsesTheAlias(t *testing.T) {
	target, _ := validBackupTarget(targetInput(), "test operator")
	if got := string(knownHostsFile(target)); got != "sifruno-backup-target "+fixtureHostKey+"\n" {
		t.Fatalf("known_hosts %q", got)
	}
	if !validStoredTarget(target) {
		t.Fatal("a canonical target must read back")
	}
	target.HostKeys = []string{fixtureHostKey + " comment"}
	if validStoredTarget(target) {
		t.Fatal("a stored host key must be canonical")
	}
}

func TestAccountDatabases(t *testing.T) {
	others := []string{"fixtureacct", "fixtureacct_x", "otheracct"}
	got, ok := accountDatabases([]string{"fixtureacct_wp", "fixtureacct_a"}, "fixtureacct", others)
	if !ok || !slices.Equal(got, []string{"fixtureacct_a", "fixtureacct_wp"}) {
		t.Fatalf("databases %v %v", got, ok)
	}
	if got, ok := accountDatabases(nil, "fixtureacct", others); !ok || len(got) != 0 {
		t.Fatal("no databases is a files-only backup")
	}
	for name, dbs := range map[string][]string{
		"another account's database":            {"otheracct_wp"},
		"inside another account's prefix":       {"fixtureacct_x_wp"},
		"the bare prefix":                       {"fixtureacct_"},
		"a name with a dot":                     {"fixtureacct_wp.x"},
		"a name with a backquote":               {"fixtureacct_w`p"},
		"a name over 64 characters":             {"fixtureacct_" + strings.Repeat("d", 60)},
		"the same name twice":                   {"fixtureacct_wp", "fixtureacct_wp"},
		"more databases than a backup may name": slices.Repeat([]string{"fixtureacct_a"}, 17),
	} {
		if _, ok := accountDatabases(dbs, "fixtureacct", others); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRestoreUserSQL(t *testing.T) {
	sql := createRestoreUserSQL("fixtureacct_wp", "sifruno_rst_0123456789abcdef", "00112233445566778899aabbccddeeff")
	want := "CREATE USER 'sifruno_rst_0123456789abcdef'@'localhost' IDENTIFIED BY '00112233445566778899aabbccddeeff' WITH MAX_USER_CONNECTIONS 5;\n" +
		"GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, DROP, ALTER, INDEX, LOCK TABLES, REFERENCES ON `fixtureacct\\_wp`.* TO 'sifruno_rst_0123456789abcdef'@'localhost';\n"
	if sql != want {
		t.Fatalf("restore user SQL:\n got %q\nwant %q", sql, want)
	}
	// No privilege that could create an object running as another user.
	for _, p := range []string{"ALL", "SUPER", "SET USER", "TRIGGER", "ROUTINE", "EVENT", "VIEW", "GRANT OPTION", "FILE"} {
		if strings.Contains(restorePrivileges, p) {
			t.Errorf("restore user may %s", p)
		}
	}
	if got := dropRestoreUserSQL("sifruno_rst_0123456789abcdef"); got != "DROP USER IF EXISTS 'sifruno_rst_0123456789abcdef'@'localhost';\n" {
		t.Fatalf("drop SQL %q", got)
	}
	// The broker never makes a database: a restore into one that is gone
	// is refused first.
	if strings.Contains(sql, "CREATE DATABASE") {
		t.Fatal("the restore user's SQL makes a database")
	}
	if got := databaseExistsSQL("fixtureacct_wp"); got != "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='fixtureacct_wp';\n" {
		t.Fatalf("exists SQL %q", got)
	}
	const fixtureSecret = "00112233445566778899aabbccddeeff"
	wantConfig := "[client]\nuser=sifruno_rst_0123456789abcdef\n" + "pass" + "word=" + fixtureSecret + "\nprotocol=socket\nsocket=/var/lib/mysql/mysql.sock\n"
	if got := string(restoreClientConfig("sifruno_rst_0123456789abcdef", fixtureSecret)); got != wantConfig {
		t.Fatalf("option file %q", got)
	}
}

func TestDatabaseToolArguments(t *testing.T) {
	dump := dumpArgs("fixtureacct_wp", []string{"a view"})
	if dump[0] != "--no-defaults" || !slices.Contains(dump, "--skip-triggers") || !slices.Contains(dump, "--single-transaction") || dump[len(dump)-2] != "--" || dump[len(dump)-1] != "fixtureacct_wp" {
		t.Fatalf("dump arguments %q", dump)
	}
	for _, a := range dump {
		if a == "--routines" || a == "--events" || a == "--triggers" || strings.HasPrefix(a, "--defaults") || strings.HasPrefix(a, "--password") {
			t.Fatalf("dump argument %q", a)
		}
	}
	if !slices.Contains(dump, "--ignore-table=fixtureacct_wp.a view") || slices.Index(dump, "--ignore-table=fixtureacct_wp.a view") > slices.Index(dump, "--") {
		t.Fatalf("a view is not left out of the tables' dump: %q", dump)
	}
	imp := importArgs("/var/lib/sifruno-restore/op/client-fixtureacct_wp.cnf", "fixtureacct_wp")
	// --defaults-file must stay first: the client reads it only there. The
	// character set follows it, so the command line wins over the file.
	if !slices.Equal(imp, []string{"--defaults-file=/var/lib/sifruno-restore/op/client-fixtureacct_wp.cnf", "--default-character-set=utf8mb4", "--binary-mode", "--batch", "--one-database", "fixtureacct_wp"}) {
		t.Fatalf("import arguments %q", imp)
	}
	if root := rootSQLArgs(); root[0] != "--no-defaults" || !slices.Contains(root, "--user=root") {
		t.Fatalf("root SQL arguments %q", root)
	}
	if got := copyArgs("/var/lib/sifruno-restore/op/files", "/home/fixtureacct"); !slices.Equal(got, []string{"-R", "-P", "--preserve=mode,timestamps,links", "--remove-destination", "-T", "--", "/var/lib/sifruno-restore/op/files", "/home/fixtureacct"}) {
		t.Fatalf("copy arguments %q", got)
	}
	obj := dbObjectsSQL("fixtureacct_wp")
	for _, table := range []string{"SCHEMATA", "VIEWS", "TRIGGERS", "ROUTINES", "EVENTS"} {
		if !strings.Contains(obj, "information_schema."+table) {
			t.Errorf("the object check misses %s", table)
		}
	}
}

// The object check's words become plain plural words in a fixed order,
// whatever order and repeats MariaDB answered with.
func TestObjectWords(t *testing.T) {
	for _, c := range []struct {
		kinds []string
		want  string
	}{
		{[]string{"trigger"}, "triggers"},
		{[]string{"trigger", "view", "trigger"}, "views and triggers"},
		{[]string{"event", "routine", "view", "trigger"}, "views, triggers, stored routines and events"},
		{[]string{"something"}, "objects other than tables"},
	} {
		if got := objectWords(c.kinds); got != c.want {
			t.Errorf("%q: %q", c.kinds, got)
		}
	}
}

func TestResticArguments(t *testing.T) {
	id := strings.Repeat("a", 32)
	got := backupArgs(Account{ID: id, Username: "fixtureacct", Domain: "fixture.example", Home: "/home/fixtureacct"}, "/state/backup/dump/"+id, []string{"fixtureacct_wp"})
	want := []string{"backup", "--json", "--host", "sifruno", "--tag", "sifruno,acct-" + id + ",site-fixture.example,db-fixtureacct_wp", "--one-file-system", "--exclude", "/home/fixtureacct/.sifruno-container", "--exclude", "/home/fixtureacct/.sifruno-cron", "/home/fixtureacct", "/state/backup/dump/" + id}
	if !slices.Equal(got, want) {
		t.Fatalf("backup arguments %q", got)
	}
	if got := forgetArgs(); !slices.Equal(got, []string{"forget", "--json", "--host", "sifruno", "--keep-within", "7d", "--keep-daily", "7", "--keep-weekly", "4", "--prune"}) {
		t.Fatalf("forget arguments %q", got)
	}
	if got := snapshotsArgs(id); !slices.Contains(got, "--no-lock") || !slices.Contains(got, "acct-"+id) {
		t.Fatalf("snapshots arguments %q", got)
	}
	if got := drillSubset(time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)); got != "1/8" {
		t.Fatalf("week 48's subset %q", got)
	}
}

func TestParseSnapshots(t *testing.T) {
	id := strings.Repeat("a", 32)
	home, dumps := "/home/fixtureacct", "/state/backup/dump/"+id
	snap := func(sid, when, host string, tags, paths []string) map[string]any {
		return map[string]any{"id": sid, "time": when, "hostname": host, "tags": tags, "paths": paths, "summary": map[string]any{"total_bytes_processed": 1234, "total_files_processed": 5}}
	}
	own := []string{"sifruno", "acct-" + id, "db-fixtureacct_wp"}
	raw, _ := json.Marshal([]any{
		snap(strings.Repeat("1", 64), "2026-11-20T01:00:00Z", "sifruno", own, []string{dumps, home}),
		snap(strings.Repeat("2", 64), "2026-11-22T01:00:00Z", "sifruno", own, []string{home, dumps}),
		snap(strings.Repeat("3", 64), "2026-11-23T01:00:00Z", "sifruno", []string{"acct-" + strings.Repeat("b", 32)}, []string{home, dumps}),
		snap(strings.Repeat("4", 64), "2026-11-23T01:00:00Z", "elsewhere", own, []string{home, dumps}),
		snap(strings.Repeat("5", 64), "2026-11-23T01:00:00Z", "sifruno", own, []string{"/home/otheracct", dumps}),
		snap("short", "2026-11-23T01:00:00Z", "sifruno", own, []string{home, dumps}),
	})
	items, err := parseSnapshots(raw, id, home, dumps)
	if err != nil || len(items) != 2 || items[0].ID != strings.Repeat("2", 64) || items[1].ID != strings.Repeat("1", 64) {
		t.Fatalf("snapshots %+v %v", items, err)
	}
	if items[0].Bytes != 1234 || items[0].Files != 5 || !slices.Equal(items[0].Databases, []string{"fixtureacct_wp"}) {
		t.Fatalf("snapshot %+v", items[0])
	}
	if _, err := parseSnapshots([]byte("not json"), id, home, dumps); !errors.Is(err, ErrBackupFailed) {
		t.Fatalf("unreadable list: %v", err)
	}
}

func TestParseResticOutput(t *testing.T) {
	out := []byte(`{"message_type":"status","percent_done":0.5}` + "\n" + `{"message_type":"summary","snapshot_id":"` + strings.Repeat("c", 64) + `","backup_start":"2026-11-24T01:00:00Z","total_files_processed":3,"total_bytes_processed":37}` + "\n")
	s, ok := parseBackupSummary(out)
	if !ok || s.SnapshotID != strings.Repeat("c", 64) || s.TotalBytes != 37 {
		t.Fatalf("summary %+v %v", s, ok)
	}
	if _, ok := parseBackupSummary([]byte(`{"message_type":"summary","snapshot_id":"x"}`)); ok {
		t.Fatal("a summary without a snapshot id must not count")
	}
	if n := parsePruneRemoved([]byte(`[{"remove":[{},{}]},{"remove":null},{"remove":[{}]}]`)); n != 3 {
		t.Fatalf("removed %d", n)
	}
}

// fakeBackup is a backupEngine that records what the store asked for.
type fakeBackup struct {
	mu          sync.Mutex
	store       *store
	backups     []string
	restores    []RestoreInput
	cleaned     []string
	failCleanup bool
	kept        []string
	failRestore error
	copying     func()             // while a restore writes into the home
	files       []RestoreFileInput // single files and folders restored
	kind        string             // what RestoreFile finds in the snapshot; "" is a file
	// listing runs while a folder is listed, with the listing's own time.
	listing     func(ctx context.Context, r record) error
	drill       DrillResult
	drillErr    error
	gate        chan struct{}
	started     chan struct{}
	seen        []backupLeftover // leftovers recorded when Restore ran
	initialized bool
	sweeps      int
	failSweep   bool
	opened      string // the password OpenTarget put into place
	failOpen    error
	here        []string   // the accounts OldWebsites was told are here
	old         *oldBackup // what the last Restore read from
	copies      []copiedState
	lock        BackupLock // what a check of an append-only target finds
	stored      *BackupStored
	measuring   func()
	checking    func() // while the storage is asked
}

// copiedState is what a server copy was given.
type copiedState struct {
	panelUID uint32
	accounts string
	database []byte
}

func (f *fakeBackup) Status(context.Context) (string, bool, error) {
	return "ssh-ed25519 AAAA sifruno-backup", true, nil
}
func (f *fakeBackup) Password() (string, error) {
	if f.opened != "" {
		return f.opened, nil
	}
	return "repository-password-fixture", nil
}
func (f *fakeBackup) OpenTarget(_ context.Context, t BackupTarget, password string) (*BackupLock, error) {
	if f.failOpen != nil {
		return nil, f.failOpen
	}
	f.opened = password
	return f.answer(t), nil
}
func (f *fakeBackup) SetTarget(_ context.Context, t BackupTarget) (bool, *BackupLock, error) {
	if f.failOpen != nil {
		return false, nil, f.failOpen
	}
	f.initialized = !f.initialized
	return f.initialized, f.answer(t), nil
}

// answer is what a check of the target finds: f.lock, checked now.
func (f *fakeBackup) answer(t BackupTarget) *BackupLock {
	if !t.AppendOnly {
		return nil
	}
	now, l := time.Now().UTC(), f.lock
	l.CheckedAt = &now
	return &l
}
func (f *fakeBackup) CheckLock(_ context.Context, t BackupTarget) BackupLock {
	if f.checking != nil {
		f.checking()
	}
	return *f.answer(t)
}
func (f *fakeBackup) Stored(context.Context, BackupTarget) *BackupStored {
	if f.measuring != nil {
		f.measuring()
	}
	return f.stored
}
func (f *fakeBackup) Backup(_ context.Context, _ BackupTarget, r record, dbs []string) (Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.backups = append(f.backups, r.Account.ID+":"+strings.Join(dbs, ","))
	return Snapshot{ID: strings.Repeat("d", 64), Databases: dbs}, nil
}
func (f *fakeBackup) Snapshots(context.Context, BackupTarget, record) ([]Snapshot, error) {
	return []Snapshot{{ID: strings.Repeat("d", 64)}}, nil
}
func (f *fakeBackup) OldWebsites(_ context.Context, _ BackupTarget, here []string) ([]OldWebsite, error) {
	f.here = here
	return []OldWebsite{{AccountID: strings.Repeat("9", 32), Username: "olduser", Domain: "old.example", Snapshots: []Snapshot{{ID: strings.Repeat("d", 64)}}}}, nil
}
func (f *fakeBackup) Restore(_ context.Context, _ BackupTarget, _ record, _ []string, in RestoreInput, old *oldBackup, _ backupLeftover) (string, error) {
	items, _ := f.store.leftovers()
	f.mu.Lock()
	f.seen = items
	f.restores, f.old = append(f.restores, in), old
	f.mu.Unlock()
	if f.started != nil {
		f.started <- struct{}{}
		<-f.gate
	}
	if in.Files && in.beforeCopy != nil {
		if err := in.beforeCopy(); err != nil {
			return "", err
		}
	}
	if f.copying != nil {
		f.copying()
	}
	if in.Files && in.copied != nil {
		in.copied()
	}
	return ConfigNone, f.failRestore
}
func (f *fakeBackup) ListFiles(ctx context.Context, _ BackupTarget, r record, in BackupFilesInput) (BackupFiles, error) {
	if f.listing != nil {
		if err := f.listing(ctx, r); err != nil {
			return BackupFiles{}, err
		}
	}
	return BackupFiles{Path: in.Path, Entries: []BackupFile{{Name: "index.php", Type: "file", Size: 12}}}, nil
}

// RestoreFile asks place as the real engine does. What it copies is a file
// that says "restored", or an empty folder.
func (f *fakeBackup) RestoreFile(_ context.Context, _ BackupTarget, r record, in RestoreFileInput, place itemPlace, _ backupLeftover) (RestoreFileResult, error) {
	items, _ := f.store.leftovers()
	f.mu.Lock()
	f.seen = items
	f.mu.Unlock()
	kind := f.kind
	if kind == "" {
		kind = "file"
	}
	if err := place.take(kind); err != nil {
		return RestoreFileResult{}, err
	}
	if in.CopyAs != "" {
		made := filepath.Join(r.Account.Home, besidePath(in.Path, place.hidden))
		info, err := os.Lstat(made)
		if err != nil || info.IsDir() != (kind == "folder") {
			return RestoreFileResult{}, fmt.Errorf("the copy's place: %v %v", info, err)
		}
		if kind == "file" {
			err = os.WriteFile(made, []byte("restored"), 0640)
		}
		if err == nil {
			err = place.name()
		}
		if err != nil {
			return RestoreFileResult{}, err
		}
	}
	f.mu.Lock()
	f.files = append(f.files, in)
	f.mu.Unlock()
	return RestoreFileResult{Snapshot: in.Snapshot, Path: in.Path, CopyAs: in.CopyAs, Type: kind, Files: 1, Bytes: 12}, f.failRestore
}
func (f *fakeBackup) Drill(_ context.Context, _ BackupTarget, r record, _ backupLeftover, now time.Time) (DrillResult, error) {
	if f.drillErr != nil {
		return DrillResult{}, f.drillErr
	}
	d := f.drill
	d.AccountID, d.CheckedAt = r.Account.ID, now
	return d, nil
}
func (f *fakeBackup) Prune(_ context.Context, _ BackupTarget, keep []string) (PruneResult, error) {
	f.kept = keep
	return PruneResult{Removed: 2}, nil
}
func (f *fakeBackup) BackupServer(_ context.Context, _ BackupTarget, state serverState) (ServerCopy, error) {
	var database bytes.Buffer
	err := state.broker(func(from io.WriterTo, size int64) error {
		if n, err := from.WriteTo(&database); err != nil || n != size {
			return fmt.Errorf("wrote %d of %d: %v", n, size, err)
		}
		return nil
	})
	if err != nil {
		return ServerCopy{}, err
	}
	f.copies = append(f.copies, copiedState{state.panelUID, string(state.accounts), database.Bytes()})
	return ServerCopy{ID: strings.Repeat("c", 64), Files: 5, Bytes: 4096, ThisServer: true}, nil
}
func (f *fakeBackup) Cleanup(_ context.Context, l backupLeftover) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failCleanup {
		return ErrUnavailable
	}
	f.cleaned = append(f.cleaned, l.Op)
	return nil
}
func (f *fakeBackup) SweepDumps() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sweeps++
	if f.failSweep {
		return ErrUnavailable
	}
	return nil
}

func backupStore(t *testing.T) (*store, *fakeBackup) {
	t.Helper()
	s, _, _ := setupStore(t)
	f := &fakeBackup{store: s}
	s.backup = f
	return s, f
}

func configureTarget(t *testing.T, s *store) BackupTargetResult {
	t.Helper()
	got, err := s.setBackupTarget(context.Background(), targetInput(), "test operator")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func restoreInput(a Account) RestoreInput {
	return RestoreInput{ExpectedRevision: a.Revision, Snapshot: strings.Repeat("d", 64), Files: true, Databases: []string{a.Username + "_wp"}, Reason: "Restore the site"}
}

// The repository password stays available until the admin confirms saving
// it, so a dropped answer does not lose it; after that no answer carries it.
func TestBackupPasswordStaysUntilSaved(t *testing.T) {
	s, _ := backupStore(t)
	ctx := context.Background()
	why := BackupPasswordInput{Reason: "Backup storage page"}
	status, err := s.backupStatus(ctx)
	if err != nil || status.Configured || status.Target != nil || !status.Ready || status.PublicKey == "" || status.PasswordSaved {
		t.Fatalf("status before a target: %+v %v", status, err)
	}
	var failed *BackupError
	if _, err := s.showBackupPassword(ctx, why, "test operator"); !errors.As(err, &failed) || failed.Step != "target" {
		t.Fatalf("the password before a target: %v", err)
	}
	if _, err := s.confirmBackupPassword(ctx, why, "test operator"); !errors.As(err, &failed) || failed.Step != "target" {
		t.Fatalf("a confirmation before a target: %v", err)
	}
	first := configureTarget(t, s)
	if first.Password != "repository-password-fixture" || !first.Initialized || !first.Status.Configured || first.Status.Target.Host != "backup.example.test" || first.Status.PasswordSaved {
		t.Fatalf("first target: %+v", first)
	}
	// The answer was lost: the admin can still read the password, and
	// saving the target again shows it again.
	got, err := s.showBackupPassword(ctx, why, "test operator")
	if err != nil || got.Password != "repository-password-fixture" {
		t.Fatalf("the password again: %+v %v", got, err)
	}
	if second := configureTarget(t, s); second.Password != "repository-password-fixture" {
		t.Fatal("an unconfirmed password must be shown again")
	}
	status, err = s.backupStatus(ctx)
	raw, _ := json.Marshal(status)
	if err != nil || !status.Configured || status.PasswordSaved || strings.Contains(string(raw), "repository-password-fixture") {
		t.Fatalf("status before the confirmation: %s %v", raw, err)
	}
	if _, err := s.confirmBackupPassword(ctx, BackupPasswordInput{Reason: "a\nb"}, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an invalid reason: %v", err)
	}
	status, err = s.confirmBackupPassword(ctx, why, "test operator")
	if err != nil || !status.PasswordSaved || !status.Configured {
		t.Fatalf("confirm: %+v %v", status, err)
	}
	if status, err = s.confirmBackupPassword(ctx, why, "test operator"); err != nil || !status.PasswordSaved {
		t.Fatalf("a second confirmation: %+v %v", status, err)
	}
	if _, err := s.showBackupPassword(ctx, why, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("the password after the confirmation: %v", err)
	}
	third := configureTarget(t, s)
	if third.Password != "" || !third.Status.PasswordSaved {
		t.Fatalf("a target change after the confirmation: %+v", third)
	}
	status, err = s.backupStatus(ctx)
	raw, _ = json.Marshal(status)
	if err != nil || !status.PasswordSaved || strings.Contains(string(raw), "repository-password-fixture") {
		t.Fatalf("status after the confirmation: %s %v", raw, err)
	}
	// A broker that showed the password once under the old rule stored
	// password_shown true: that counts as saved.
	var stored map[string]any
	s.readBackup("target", &stored)
	if stored["password_shown"] != true {
		t.Fatalf("stored target %v", stored)
	}
	bad := targetInput()
	bad.Host = "-oProxyCommand=x"
	if _, err := s.setBackupTarget(ctx, bad, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an invalid target: %v", err)
	}
}

func openInput() BackupOpenInput {
	t := targetInput()
	return BackupOpenInput{Host: t.Host, Port: t.Port, User: t.User, Path: t.Path, KnownHosts: t.KnownHosts, Password: strings.Repeat("A", 43), Reason: "Open the backups of the old server"}
}

// A saved password opens an existing repository, and no answer carries it.
// One in use is replaced only when it is saved and the admin asks for it.
func TestOpenBackupTarget(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	for _, change := range []func(*BackupOpenInput){
		func(in *BackupOpenInput) { in.Password = "short" },
		func(in *BackupOpenInput) { in.Password = strings.Repeat("A", 42) + "\n" },
		func(in *BackupOpenInput) { in.Host = "-oProxyCommand=x" },
		func(in *BackupOpenInput) { in.Reason = "" },
	} {
		in := openInput()
		change(&in)
		if _, err := s.openBackupTarget(ctx, in, "test operator"); !errors.Is(err, ErrInvalid) || f.opened != "" {
			t.Fatalf("%+v: %v", in, err)
		}
	}
	f.failOpen = &BackupError{Step: "password", Detail: "no"}
	if _, err := s.openBackupTarget(ctx, openInput(), "test operator"); !errors.Is(err, ErrBackupFailed) {
		t.Fatalf("a password that does not open it: %v", err)
	}
	if status, err := s.backupStatus(ctx); err != nil || status.Configured {
		t.Fatalf("a refused repository was saved: %+v %v", status, err)
	}
	f.failOpen = nil
	status, err := s.openBackupTarget(ctx, openInput(), "test operator")
	raw, _ := json.Marshal(status)
	if err != nil || !status.Configured || !status.PasswordSaved || status.Target.Path != openInput().Path || strings.Contains(string(raw), openInput().Password) {
		t.Fatalf("opened: %s %v", raw, err)
	}
	if _, err := s.showBackupPassword(ctx, BackupPasswordInput{Reason: "Show"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("the password the admin typed must not be shown: %v", err)
	}
	// The same password again only moves the target.
	if _, err := s.openBackupTarget(ctx, openInput(), "test operator"); err != nil {
		t.Fatal(err)
	}
	other := openInput()
	other.Password = strings.Repeat("B", 43)
	var failed *BackupError
	if _, err := s.openBackupTarget(ctx, other, "test operator"); !errors.As(err, &failed) || failed.Step != "in_use" || !strings.Contains(failed.Detail, "keeps no copy") || f.opened != openInput().Password {
		t.Fatalf("a password in use was replaced without asking: %v", err)
	}
	other.Replace = true
	if _, err := s.openBackupTarget(ctx, other, "test operator"); err != nil || f.opened != other.Password {
		t.Fatalf("asked to replace: %v", err)
	}
}

// A password nobody has confirmed saving is not replaced, whatever is asked.
func TestOpenBackupTargetKeepsAnUnsavedPassword(t *testing.T) {
	s, f := backupStore(t)
	configureTarget(t, s)
	in := openInput()
	in.Replace = true
	var failed *BackupError
	if _, err := s.openBackupTarget(context.Background(), in, "test operator"); !errors.As(err, &failed) || failed.Step != "in_use" || !strings.Contains(failed.Detail, "nobody has confirmed saving") || f.opened != "" {
		t.Fatalf("an unsaved password was replaced: %v", err)
	}
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	if _, err := s.openBackupTarget(context.Background(), in, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a password change during a backup: %v", err)
	}
}

// The status never waits for a running backup, and a target change does
// not queue behind one: it is refused at once.
func TestBackupStatusAndTargetDoNotWaitForABackup(t *testing.T) {
	s, _ := backupStore(t)
	configureTarget(t, s)
	s.backupMu.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := s.backupStatus(context.Background())
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the status waited for the backup lock")
	}
	if _, err := s.setBackupTarget(context.Background(), targetInput(), "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a target change during a backup: %v", err)
	}
	s.backupMu.Unlock()
}

func TestRestoreArgumentsLeaveSELinuxLabels(t *testing.T) {
	if got := restoreArgs("abc:/home/fixtureacct", "/var/lib/sifruno-restore/op/files", false); !slices.Equal(got, []string{"restore", "--json", "--sparse", "--exclude-xattr", "security.selinux", "abc:/home/fixtureacct", "--target", "/var/lib/sifruno-restore/op/files"}) {
		t.Fatalf("restore arguments %q", got)
	}
	if got := restoreArgs("abc", "/x/all", true); !slices.Contains(got, "--verify") || !slices.Contains(got, "--sparse") {
		t.Fatalf("drill restore arguments %q", got)
	}
}

func TestDiskSpaceRules(t *testing.T) {
	const gib = 1 << 30
	for _, c := range []struct{ total, margin uint64 }{{10 * gib, 2 * gib}, {40 * gib, 2 * gib}, {100 * gib, 5 * gib}, {2000 * gib, 100 * gib}} {
		if got := freeMargin(c.total); got != c.margin {
			t.Errorf("margin of %d GiB: %d", c.total/gib, got/gib)
		}
	}
	if roomLeft(1*gib, 100*gib) != 0 || roomLeft(6*gib, 100*gib) != gib {
		t.Fatal("room beyond the margin")
	}
	if got := restoreNeed(1000, 10, 4096); got != 1000+40960 {
		t.Fatalf("need %d", got)
	}
	if restoreNeed(^uint64(0)-5, 1, 4096) != ^uint64(0) || restoreNeed(1, ^uint64(0)/2, 4096) != ^uint64(0) {
		t.Fatal("an estimate that overflows must not fit")
	}
	if spaceForRestore(gib, 7*gib, 100*gib) != nil {
		t.Fatal("1 GiB with 2 GiB beyond the margin must fit")
	}
	err := spaceForRestore(3*gib, 7*gib, 100*gib)
	var failed *BackupError
	if !errors.As(err, &failed) || failed.Step != "space" || failed.Detail != "The backup needs up to 3.0 GiB of disk to restore, and the server has 7.0 GiB free, of which 5.0 GiB must stay free for the server itself. Free up disk space on the server, then try again." {
		t.Fatalf("refusal %v", err)
	}
	if size, entries, ok := parseRestoreSize([]byte(`{"total_size":1234,"total_file_count":7,"snapshots_count":1}`)); !ok || size != 1234 || entries != 7 {
		t.Fatalf("stats %d %d %v", size, entries, ok)
	}
	if size, entries, ok := parseRestoreSize([]byte(`{"total_size":0,"snapshots_count":1}`)); !ok || size != 0 || entries != 0 {
		t.Fatal("restic leaves out a zero count")
	}
	for _, bad := range []string{`{"snapshots_count":1}`, `{"total_size":-1,"total_file_count":1}`, `not json`} {
		if _, _, ok := parseRestoreSize([]byte(bad)); ok {
			t.Errorf("%s: accepted", bad)
		}
	}
	for n, want := range map[uint64]string{0: "0 bytes", 1023: "1023 bytes", 1536: "1.5 KiB", 300 << 20: "300.0 MiB", maxDumpBytes: "32.0 GiB"} {
		if got := byteSize(n); got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
}

func TestBackupNeedsATargetAndJournalsNothing(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	a := createFixture(t, s)
	before := recordFor(t, s, a.ID)
	_, err := s.backupAccount(ctx, a.ID, BackupInput{Databases: []string{"fixtureacct_wp"}, Reason: "Nightly backup"}, "scheduler")
	var failed *BackupError
	if !errors.As(err, &failed) || failed.Step != "target" {
		t.Fatalf("backup without a target: %v", err)
	}
	configureTarget(t, s)
	got, err := s.backupAccount(ctx, a.ID, BackupInput{Databases: []string{"fixtureacct_wp"}, Reason: "Nightly backup"}, "scheduler")
	if err != nil || got.ID == "" || !slices.Equal(f.backups, []string{a.ID + ":fixtureacct_wp"}) {
		t.Fatalf("backup: %+v %v %v", got, err, f.backups)
	}
	if _, err := s.backupAccount(ctx, a.ID, BackupInput{Databases: []string{"otheracct_wp"}, Reason: "Nightly backup"}, "scheduler"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("another account's database: %v", err)
	}
	if _, err := s.backupAccount(ctx, strings.Repeat("f", 32), BackupInput{Reason: "Nightly backup"}, "scheduler"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
	if after := recordFor(t, s, a.ID); after.HistorySequence != before.HistorySequence || after.Account != before.Account {
		t.Fatal("a backup wrote to the account's journal")
	}
	items, err := s.listBackups(ctx, a.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %v %v", items, err)
	}
	s.backup = nil
	if _, err := s.backupAccount(ctx, a.ID, BackupInput{Reason: "Nightly backup"}, "scheduler"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("backups off: %v", err)
	}
}

// The restore's staging folder and temporary database users are recorded
// before the engine makes them and cleared once removed; what cannot be
// removed stays recorded and is removed before the next operation.
func TestRestoreRecordsItsLeftoversFirst(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	a := createFixture(t, s)
	configureTarget(t, s)
	before := recordFor(t, s, a.ID)
	got, err := s.restoreAccount(ctx, a.ID, restoreInput(a), "test operator")
	if err != nil || !got.Files || !slices.Equal(got.Databases, []string{"fixtureacct_wp"}) {
		t.Fatalf("restore: %+v %v", got, err)
	}
	if len(f.seen) != 1 || !f.seen[0].valid() || !restoreUserPattern.MatchString(f.seen[0].Users["fixtureacct_wp"]) || !nativeHashPattern.MatchString(f.seen[0].SignIn) || f.seen[0].secret != "" {
		t.Fatalf("leftovers when the engine ran: %+v", f.seen)
	}
	if items, _ := s.leftovers(); len(items) != 0 || !slices.Equal(f.cleaned, []string{f.seen[0].Op}) {
		t.Fatalf("after the restore: %+v cleaned %v", items, f.cleaned)
	}
	if after := recordFor(t, s, a.ID); after.HistorySequence != before.HistorySequence || len(s.installing) != 0 {
		t.Fatal("a restore journaled or left the account busy")
	}
	// A failed restore whose cleanup also fails keeps its entry.
	f.failRestore, f.failCleanup = &BackupError{Step: "import", Detail: "ERROR 1064"}, true
	_, err = s.restoreAccount(ctx, a.ID, restoreInput(a), "test operator")
	var failed *BackupError
	if !errors.As(err, &failed) || failed.Step != "import" {
		t.Fatalf("failed restore: %v", err)
	}
	kept, _ := s.leftovers()
	if len(kept) != 1 {
		t.Fatalf("an uncleaned restore must stay recorded: %+v", kept)
	}
	// The next operation removes it first.
	f.failRestore, f.failCleanup = nil, false
	if _, err := s.backupAccount(ctx, a.ID, BackupInput{Reason: "Nightly backup"}, "scheduler"); err != nil {
		t.Fatal(err)
	}
	if items, _ := s.leftovers(); len(items) != 0 || !slices.Contains(f.cleaned, kept[0].Op) {
		t.Fatalf("the next operation did not clean up: %+v %v", items, f.cleaned)
	}
}

// At start the broker removes what a restore or drill interrupted by a
// crash left; what it cannot remove yet stays listed and is not an error
// that stops the broker.
func TestBrokerStartCleansBackupLeftovers(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	l := backupLeftover{Op: strings.Repeat("b", 32), Users: map[string]string{"fixtureacct_wp": "sifruno_rst_0123456789abcdef"}}
	if err := s.recordLeftover(l); err != nil {
		t.Fatal(err)
	}
	f.failCleanup = true
	if err := s.cleanBackupLeftoversAtStart(ctx); err == nil {
		t.Fatal("a leftover that could not be removed must be reported")
	}
	if items, _ := s.leftovers(); len(items) != 1 {
		t.Fatalf("the leftover must stay listed for the next operation: %+v", items)
	}
	f.failCleanup = false
	if err := s.cleanBackupLeftoversAtStart(ctx); err != nil {
		t.Fatal(err)
	}
	if items, _ := s.leftovers(); len(items) != 0 || !slices.Equal(f.cleaned, []string{l.Op}) {
		t.Fatalf("after a clean start: %+v cleaned %v", items, f.cleaned)
	}
	// Leftover dumps are swept at every start; a failed sweep is reported
	// and does not keep the restore leftovers from being cleaned.
	if f.sweeps != 2 {
		t.Fatalf("dumps swept %d times over two starts", f.sweeps)
	}
	f.failSweep = true
	if err := s.recordLeftover(l); err != nil {
		t.Fatal(err)
	}
	if err := s.cleanBackupLeftoversAtStart(ctx); err == nil {
		t.Fatal("a failed dump sweep must be reported")
	}
	if items, _ := s.leftovers(); len(items) != 0 {
		t.Fatalf("a failed sweep stopped the restore cleanup: %+v", items)
	}
	f.failSweep = false
	s.backup = nil
	if err := s.cleanBackupLeftoversAtStart(ctx); err != nil {
		t.Fatalf("backups off: %v", err)
	}
}

func TestRestoreRefusals(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	a := createFixture(t, s)
	configureTarget(t, s)
	for name, change := range map[string]func(*RestoreInput){
		"stale revision": func(in *RestoreInput) { in.ExpectedRevision++ },
	} {
		in := restoreInput(a)
		change(&in)
		if _, err := s.restoreAccount(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, change := range map[string]func(*RestoreInput){
		"another account's database": func(in *RestoreInput) { in.Databases = []string{"otheracct_wp"} },
		"short snapshot id":          func(in *RestoreInput) { in.Snapshot = "dddddddd" },
		"nothing to restore":         func(in *RestoreInput) { in.Files, in.Databases = false, nil },
		"no revision":                func(in *RestoreInput) { in.ExpectedRevision = 0 },
	} {
		in := restoreInput(a)
		change(&in)
		if _, err := s.restoreAccount(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(f.restores) != 0 {
		t.Fatal("a refused restore reached the engine")
	}
}

// A restore runs outside the broker lock but holds its account busy: the
// copy and the import run as the site user.
func TestRestoreHoldsTheAccountBusy(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	a := createFixture(t, s)
	configureTarget(t, s)
	f.started, f.gate = make(chan struct{}, 1), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.restoreAccount(ctx, a.ID, restoreInput(a), "test operator")
		done <- err
	}()
	<-f.started
	if _, err := s.list(ctx); err != nil {
		t.Fatalf("list during a restore: %v", err)
	}
	if _, err := s.delete(ctx, a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "Remove"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete during a restore: %v", err)
	}
	if _, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Pause"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("suspend during a restore: %v", err)
	}
	if _, err := s.restoreAccount(ctx, a.ID, restoreInput(a), "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second restore during the first: %v", err)
	}
	close(f.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := s.delete(ctx, a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "Remove"}, "test operator"); err != nil {
		t.Fatalf("delete after the restore: %v", err)
	}
}

func TestDrillReportsAFailedStepAsAResult(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	a := createFixture(t, s)
	got, err := s.drillAccount(ctx, a.ID, DrillInput{Reason: "Weekly restore drill"}, "scheduler")
	if err != nil || got.Passed || got.Step != "target" || got.AccountID != a.ID {
		t.Fatalf("drill without a target: %+v %v", got, err)
	}
	configureTarget(t, s)
	f.drill = DrillResult{Snapshot: strings.Repeat("d", 64), Passed: true, Files: 12, Subset: "1/8"}
	got, err = s.drillAccount(ctx, a.ID, DrillInput{Reason: "Weekly restore drill"}, "scheduler")
	if err != nil || !got.Passed || got.Files != 12 || got.CheckedAt.IsZero() {
		t.Fatalf("drill: %+v %v", got, err)
	}
	f.drillErr = &BackupError{Step: "compare", Detail: "/home/fixtureacct/public_html/index.php was not restored"}
	got, err = s.drillAccount(ctx, a.ID, DrillInput{Reason: "Weekly restore drill"}, "scheduler")
	if err != nil || got.Passed || got.Step != "compare" || !strings.Contains(got.Detail, "index.php") {
		t.Fatalf("failed drill: %+v %v", got, err)
	}
	if items, _ := s.leftovers(); len(items) != 0 {
		t.Fatalf("a drill left its staging recorded: %+v", items)
	}
}

func TestBackupHTTPContract(t *testing.T) {
	s, f := backupStore(t)
	a := createFixture(t, s)
	h := handler(s)
	call := func(method, path, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://unix"+path, strings.NewReader(payload))
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	target, _ := json.Marshal(map[string]any{"actor": "test operator", "input": targetInput()})
	if rec := call("POST", "/v1/backup/target", strings.Replace(string(target), `"host"`, `"command":"x","host"`, 1)); rec.Code != 400 {
		t.Fatalf("an unknown key must be refused: %d", rec.Code)
	}
	rec := call("POST", "/v1/backup/target", string(target))
	var result BackupTargetResult
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.Password == "" {
		t.Fatalf("target over HTTP: %d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", "/v1/backup", ""); rec.Code != 200 || strings.Contains(rec.Body.String(), result.Password) || !strings.Contains(rec.Body.String(), `"password_saved":false`) {
		t.Fatalf("status over HTTP: %d %s", rec.Code, rec.Body)
	}
	reason, _ := json.Marshal(map[string]any{"actor": "test operator", "input": BackupPasswordInput{Reason: "Backup storage page"}})
	if rec := call("POST", "/v1/backup/password", strings.Replace(string(reason), `"reason"`, `"show":true,"reason"`, 1)); rec.Code != 400 {
		t.Fatalf("an unknown key must be refused: %d", rec.Code)
	}
	if rec := call("POST", "/v1/backup/password", string(reason)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"password":"`+result.Password+`"`) {
		t.Fatalf("the password again over HTTP: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/v1/backup/password-saved", string(reason)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"password_saved":true`) || strings.Contains(rec.Body.String(), result.Password) {
		t.Fatalf("confirm over HTTP: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/v1/backup/password", string(reason)); rec.Code != 409 || strings.Contains(rec.Body.String(), result.Password) {
		t.Fatalf("the password after the confirmation over HTTP: %d %s", rec.Code, rec.Body)
	}
	in := openInput()
	open, _ := json.Marshal(map[string]any{"actor": "test operator", "input": in})
	if rec := call("POST", "/v1/backup/open", strings.Replace(string(open), `"replace"`, `"init":true,"replace"`, 1)); rec.Code != 400 {
		t.Fatalf("an unknown key must be refused: %d", rec.Code)
	}
	if rec := call("POST", "/v1/backup/open", string(open)); rec.Code != 422 || !strings.Contains(rec.Body.String(), `"step":"in_use"`) || strings.Contains(rec.Body.String(), in.Password) {
		t.Fatalf("a password in use over HTTP: %d %s", rec.Code, rec.Body)
	}
	in.Replace = true
	open, _ = json.Marshal(map[string]any{"actor": "test operator", "input": in})
	if rec := call("POST", "/v1/backup/open", string(open)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"password_saved":true`) || strings.Contains(rec.Body.String(), in.Password) || f.opened != in.Password {
		t.Fatalf("open over HTTP: %d %s", rec.Code, rec.Body)
	}
	backup, _ := json.Marshal(map[string]any{"actor": "scheduler", "input": BackupInput{Databases: []string{"fixtureacct_wp"}, Reason: "Nightly backup"}})
	if rec := call("POST", "/v1/accounts/"+a.ID+"/backup", string(backup)); rec.Code != 200 {
		t.Fatalf("backup over HTTP: %d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", "/v1/accounts/"+a.ID+"/backups", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"items":[{"id":"`) {
		t.Fatalf("list over HTTP: %d %s", rec.Code, rec.Body)
	}
	f.failRestore = &BackupError{Step: "copy", Detail: "cp: cannot create regular file"}
	restore, _ := json.Marshal(map[string]any{"actor": "test operator", "input": restoreInput(a)})
	rec = call("POST", "/v1/accounts/"+a.ID+"/restore", string(restore))
	var failure struct{ Error, Step, Detail string }
	if rec.Code != 422 || json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure.Error != "backup_failed" || failure.Step != "copy" {
		t.Fatalf("failed restore over HTTP: %d %s", rec.Code, rec.Body)
	}
	drill, _ := json.Marshal(map[string]any{"actor": "test operator", "input": DrillInput{Reason: "Restore drill"}})
	if rec := call("POST", "/v1/accounts/"+a.ID+"/drill", string(drill)); rec.Code != 200 {
		t.Fatalf("drill over HTTP: %d %s", rec.Code, rec.Body)
	}
	prune, _ := json.Marshal(map[string]any{"actor": "scheduler", "input": PruneInput{Reason: "Weekly prune"}})
	if rec := call("POST", "/v1/backup/prune", string(prune)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"removed":2`) {
		t.Fatalf("prune over HTTP: %d %s", rec.Code, rec.Body)
	}
	server, _ := json.Marshal(map[string]any{"actor": "scheduler", "input": ServerCopyInput{Reason: "Nightly copy"}})
	if rec := call("POST", "/v1/backup/server", string(server)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"this_server":true`) || len(f.copies) != 1 {
		t.Fatalf("server copy over HTTP: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/v1/backup/server", `{"actor":"scheduler","input":{"reason":"Nightly copy","path":"/etc"}}`); rec.Code != 400 || len(f.copies) != 1 {
		t.Fatalf("a server copy of a named folder: %d %s", rec.Code, rec.Body)
	}
}

// Restoring a live site's files copies the staged home over the real one,
// and with its mode the copy takes the staged folder's ACL, which has no
// entry for the web server: the dev VM's backups proof saw the site answer
// 403 after a restore. The restore grants the web server's access again;
// a database-only restore leaves the folders alone; a failed grant says the
// files are back but the site may answer 403.
func TestRestoreGrantsWebAccessAgain(t *testing.T) {
	s, native := webStore(t)
	f := &fakeBackup{store: s}
	s.backup = f
	ctx := context.Background()
	live := liveFixture(t, s)
	configureTarget(t, s)
	grants := native.webGrants
	if _, err := s.restoreAccount(ctx, live.Account.ID, restoreInput(live.Account), "test operator"); err != nil {
		t.Fatal(err)
	}
	if native.webGrants != grants+1 {
		t.Fatalf("a files restore granted web access %d times", native.webGrants-grants)
	}
	onlyDB := restoreInput(live.Account)
	onlyDB.Files = false
	if _, err := s.restoreAccount(ctx, live.Account.ID, onlyDB, "test operator"); err != nil || native.webGrants != grants+1 {
		t.Fatalf("a database-only restore: %v, grants %d", err, native.webGrants-grants)
	}
	logged := captureRecoveryLog(t)
	native.failure = "grant-acl"
	_, err := s.restoreAccount(ctx, live.Account.ID, restoreInput(live.Account), "test operator")
	native.failure = ""
	var failed *BackupError
	if !errors.As(err, &failed) || failed.Step != "copy" || !strings.Contains(failed.Detail, "files were restored") {
		t.Fatalf("a failed grant after the copy: %v", err)
	}
	// Only an admin restores, so the step is the admin's own.
	if !strings.Contains(failed.Detail, "journalctl -u sifruno-broker") || strings.Contains(failed.Detail, "whoever runs") {
		t.Fatalf("the failed grant gives no step: %s", failed.Detail)
	}
	// And the log it names says why.
	if want := `sifruno broker: restore: account=` + live.Account.ID + ` step="grant web access" error="unavailable"`; !strings.Contains(logged.String(), want) {
		t.Fatalf("log: %q", logged.String())
	}
	if items, _ := s.leftovers(); len(items) != 0 {
		t.Fatalf("leftovers after the failed grant: %+v", items)
	}
}

// The web server keeps a page for up to a week and does not see that the
// database under it changed: on the dev VM a database-only restore went on
// showing the page from before it. Every restore of a live site empties its
// page cache, a failed one too, since a part may be back by then. A cache
// that cannot be emptied is logged and leaves the restore's answer alone.
func TestRestoreEmptiesTheSitesPageCache(t *testing.T) {
	s, native := webStore(t)
	f := &fakeBackup{store: s}
	s.backup = f
	ctx := context.Background()
	live := liveFixture(t, s)
	configureTarget(t, s)
	f.copying = func() {
		if n := len(native.cachesEmptied); n != len(f.restores)-1 {
			t.Errorf("the cache was emptied %d times before restore %d was done", n, len(f.restores))
		}
	}
	onlyDB := restoreInput(live.Account)
	onlyDB.Files = false
	if _, err := s.restoreAccount(ctx, live.Account.ID, onlyDB, "test operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.restoreAccount(ctx, live.Account.ID, restoreInput(live.Account), "test operator"); err != nil {
		t.Fatal(err)
	}
	f.failRestore = &BackupError{Step: "import", Detail: "stopped"}
	if _, err := s.restoreAccount(ctx, live.Account.ID, onlyDB, "test operator"); err == nil {
		t.Fatal("a failed restore answered no error")
	}
	f.failRestore = nil
	if id := live.Account.ID; !slices.Equal(native.cachesEmptied, []string{id, id, id}) {
		t.Fatalf("caches emptied: %q", native.cachesEmptied)
	}
	logged := captureRecoveryLog(t)
	native.failure = "cache-empty"
	f.copying = nil
	if _, err := s.restoreAccount(ctx, live.Account.ID, onlyDB, "test operator"); err != nil {
		t.Fatalf("a cache that stays failed the restore: %v", err)
	}
	native.failure = ""
	if want := `sifruno broker: restore: account=` + live.Account.ID + ` step="empty the site's page cache /var/lib/sifruno-lscache/sifruno-u`; !strings.Contains(logged.String(), want) {
		t.Fatalf("log: %q", logged.String())
	}
}
