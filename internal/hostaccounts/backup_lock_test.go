package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHeardTellsTheKeysProgramFromSFTPAndAShell(t *testing.T) {
	settings := "\x00\x00\x24\x04\x00\x00\x00\x00\x00\x00\x05\x00\x10\x00\x00"
	for name, c := range map[string]struct{ said, sftp, command string }{
		"rclone":                 {settings, heardTied, heardTied},
		"half an answer":         {settings[:8], heardNothing, heardNothing},
		"an SFTP server":         {"\x00\x00\x00\x05\x02\x00\x00\x00\x03", heardOpen, heardNothing},
		"a shell":                {"word\n", heardNothing, heardOpen},
		"a shell with a welcome": {"Welcome to the storage.\r\nword\r\n", heardOther, heardOpen},
		"the command as an echo": {"unknown command: echo word\n", heardOther, heardNothing},
		"nothing":                {"", heardNothing, heardNothing},
	} {
		if got := heardSFTP([]byte(c.said)); got != c.sftp {
			t.Errorf("%s as SFTP: %q", name, got)
		}
		if got := heardCommand([]byte(c.said), "word"); got != c.command {
			t.Errorf("%s as a command: %q", name, got)
		}
	}
}

func TestLockNowNeverTrustsAnOldAnswer(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	locked := storedTarget{Target: BackupTarget{User: "sifbackup", Path: "/srv/backups/web1", AppendOnly: true}}
	for name, c := range map[string]struct {
		lock       *BackupLock
		state, why string
	}{
		"never checked":        {nil, LockUnknown, "never"},
		"no time":              {&BackupLock{State: Locked}, LockUnknown, "never"},
		"last night":           {&BackupLock{State: Locked, CheckedAt: at(-10 * time.Hour)}, Locked, ""},
		"four nights ago":      {&BackupLock{State: Locked, CheckedAt: at(-96 * time.Hour)}, LockUnknown, "old"},
		"from the future":      {&BackupLock{State: Locked, CheckedAt: at(48 * time.Hour)}, LockUnknown, "old"},
		"not locked, and old":  {&BackupLock{State: NotLocked, Why: "sftp", CheckedAt: at(-96 * time.Hour)}, NotLocked, "sftp"},
		"not known last night": {&BackupLock{State: LockUnknown, Why: "connect", CheckedAt: at(-time.Hour)}, LockUnknown, "connect"},
	} {
		locked.Lock = c.lock
		if got := locked.lockNow(now); got.State != c.state || got.Why != c.why {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := (storedTarget{Lock: &BackupLock{State: Locked, CheckedAt: at(0)}}).lockNow(now); got != nil {
		t.Fatalf("an SFTP target has a lock: %+v", got)
	}
}

// Overdue goes by each website's own newest backup: a deleted website's
// last ones stay, as restic's own rule keeps them.
func TestParseStored(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) string { return now.AddDate(0, 0, -n).Format(time.RFC3339) }
	line := func(n int, paths string) string { return `{"time":"` + day(n) + `","paths":[` + paths + `]}` }
	got, ok := parseStored([]byte("["+strings.Join([]string{
		line(0, `"/home/a","/dump/a"`), line(67, `"/dump/a","/home/a"`), line(69, `"/home/a","/dump/a"`), line(90, `"/home/a","/dump/a"`),
		line(200, `"/home/gone"`), line(230, `"/home/gone"`),
		line(-400, `"/home/a","/dump/a"`), // made by somebody who wants the rest to look old
	}, ",")+"]"), now)
	if !ok || got.Backups != 7 || got.Overdue != 2 || got.Oldest.Format(time.RFC3339) != day(230) {
		t.Fatalf("got %+v %v", got, ok)
	}
	if got, ok := parseStored([]byte("[]"), now); !ok || got.Backups != 0 || got.Oldest != nil {
		t.Fatalf("no backups: %+v %v", got, ok)
	}
	if _, ok := parseStored([]byte("{"), now); ok {
		t.Fatal("half an answer counted")
	}
}

func lockedInput() BackupTargetInput {
	in := targetInput()
	in.AppendOnly = true
	return in
}

func TestAppendOnlyTargetKeepsItsCheck(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	check := BackupLockInput{Reason: "Backup storage page"}
	var failed *BackupError
	if _, err := s.checkBackupLock(ctx, check, "admin"); !errors.As(err, &failed) || failed.Step != "target" {
		t.Fatalf("without storage: %v", err)
	}
	if _, err := s.checkBackupLock(ctx, BackupLockInput{}, "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("without a reason: %v", err)
	}
	f.lock, f.stored = BackupLock{State: Locked}, &BackupStored{Bytes: 5, Backups: 1}
	set, err := s.setBackupTarget(ctx, lockedInput(), "admin")
	if err != nil || !set.Status.Target.AppendOnly || set.Status.Lock == nil || set.Status.Lock.State != Locked || set.Status.Lock.LockedAt == nil || set.Status.Lock.Stored.Bytes != 5 {
		t.Fatalf("set-up: %+v %v", set.Status.Lock, err)
	}
	if _, err := s.confirmBackupPassword(ctx, BackupPasswordInput{Reason: "Saved"}, "admin"); err != nil {
		t.Fatal(err)
	}
	// A night that did not reach the storage keeps what is still true.
	f.lock, f.stored = BackupLock{State: LockUnknown, Why: "connect", Detail: "no route"}, nil
	got, err := s.checkBackupLock(ctx, check, "admin")
	if err != nil || got.Lock.State != LockUnknown || got.Lock.LockedAt == nil || got.Lock.Stored == nil || !got.PasswordSaved {
		t.Fatalf("not reached: %+v %v", got.Lock, err)
	}
	f.lock = BackupLock{State: NotLocked, Why: "deleted"}
	if got, err = s.checkBackupLock(ctx, check, "admin"); err != nil || got.Lock.State != NotLocked {
		t.Fatalf("not locked: %+v %v", got.Lock, err)
	}
	// Two at a time: the second is told so.
	f.checking = func() {
		if _, err := s.checkBackupLock(ctx, check, "admin"); !errors.Is(err, ErrConflict) {
			t.Errorf("a second check: %v", err)
		}
	}
	if _, err = s.checkBackupLock(ctx, check, "admin"); err != nil {
		t.Fatal(err)
	}
	// The storage is changed while it is asked: the answer is not the new
	// one's. Back to SFTP there is nothing to check.
	f.checking = func() {
		if _, err := s.setBackupTarget(ctx, targetInput(), "admin"); err != nil {
			t.Error(err)
		}
	}
	if _, err = s.checkBackupLock(ctx, check, "admin"); !errors.Is(err, ErrConflict) {
		t.Fatalf("for another storage: %v", err)
	}
	if got, err = s.backupStatus(ctx); err != nil || got.Lock != nil || got.Target.AppendOnly {
		t.Fatalf("SFTP again: %+v %v", got, err)
	}
	if _, err = s.checkBackupLock(ctx, check, "admin"); !errors.As(err, &failed) || failed.Step != "plain" {
		t.Fatalf("an SFTP storage: %v", err)
	}
}

// The check runs beside a backup that takes hours.
func TestLockCheckDoesNotWaitForABackup(t *testing.T) {
	s, f := backupStore(t)
	f.lock = BackupLock{State: Locked}
	if _, err := s.setBackupTarget(context.Background(), lockedInput(), "admin"); err != nil {
		t.Fatal(err)
	}
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	if got, err := s.checkBackupLock(context.Background(), BackupLockInput{Reason: "Nightly check"}, "scheduler"); err != nil || got.Lock.State != Locked {
		t.Fatalf("got %+v %v", got.Lock, err)
	}
}

func TestPruneDoesNotRunOnAnAppendOnlyTarget(t *testing.T) {
	s, f := backupStore(t)
	f.lock = BackupLock{State: Locked}
	ctx := context.Background()
	if _, err := s.setBackupTarget(ctx, lockedInput(), "admin"); err != nil {
		t.Fatal(err)
	}
	var failed *BackupError
	if got, err := s.pruneBackups(ctx, PruneInput{Reason: "Weekly prune"}, "scheduler"); !errors.As(err, &failed) || failed.Step != "locked" || got.Removed != 0 {
		t.Fatalf("got %+v %v", got, err)
	}
	if _, err := s.setBackupTarget(ctx, targetInput(), "admin"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.pruneBackups(ctx, PruneInput{Reason: "Weekly prune"}, "scheduler"); err != nil || got.Removed != 2 {
		t.Fatalf("SFTP: %+v %v", got, err)
	}
}

// An SFTP target's record and answers hold nothing new, so an update
// changes none, and an older broker reads an append-only target's record as
// an SFTP one: there its key's own program does not speak SFTP.
func TestTargetRecordsFitOlderBrokers(t *testing.T) {
	s, f := backupStore(t)
	f.lock = BackupLock{State: Locked}
	ctx := context.Background()
	record := func() map[string]any {
		var got map[string]any
		if found, err := s.readBackup("target", &got); err != nil || !found {
			t.Fatal(found, err)
		}
		return got
	}
	if _, err := s.setBackupTarget(ctx, targetInput(), "admin"); err != nil {
		t.Fatal(err)
	}
	plain := record()
	if _, has := plain["lock"]; has || len(plain["target"].(map[string]any)) != 5 {
		t.Fatalf("an SFTP record: %v", plain)
	}
	if _, err := s.setBackupTarget(ctx, lockedInput(), "admin"); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(record())
	var old struct {
		Target struct {
			Host, User, Path string
			Port             int
			HostKeys         []string `json:"host_keys"`
		} `json:"target"`
		PasswordSaved bool `json:"password_shown"`
	}
	in := targetInput()
	if json.Unmarshal(raw, &old) != nil || old.Target.Host != in.Host || old.Target.Port != in.Port || old.Target.User != in.User || old.Target.Path != in.Path || len(old.Target.HostKeys) != 1 {
		t.Fatalf("an older broker reads %+v", old)
	}
	sftp, _ := resticGlobal("/var/lib/sifruno-broker/backup", "known_hosts", BackupTarget{Host: in.Host, Port: in.Port, User: in.User, Path: in.Path})
	if want := []string{"--cache-dir", "/var/lib/sifruno-broker/backup/cache", "--retry-lock", "10m"}; !slices.Equal(sftp[4:], want) {
		t.Fatalf("SFTP arguments: %v", sftp)
	}
}

func TestLockCheckHTTPContract(t *testing.T) {
	s, f := backupStore(t)
	f.lock = BackupLock{State: NotLocked, Why: "sftp", Detail: "fixture"}
	h := handler(s)
	call := func(path string, input any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]any{"actor": "test operator", "input": input})
		req := httptest.NewRequest("POST", "http://unix"+path, strings.NewReader(string(b)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := call("/v1/backup/target", lockedInput()); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"append_only":true`) {
		t.Fatalf("target: %d %s", rec.Code, rec.Body)
	}
	rec := call("/v1/backup/lock-check", BackupLockInput{Reason: "Backup storage page"})
	var got BackupStatus
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Lock == nil || got.Lock.State != NotLocked || got.Lock.Why != "sftp" {
		t.Fatalf("check: %d %s", rec.Code, rec.Body)
	}
	if rec := call("/v1/backup/lock-check", map[string]any{"reason": "x", "path": "/"}); rec.Code != 400 {
		t.Fatalf("an unknown key: %d", rec.Code)
	}
	in := openInput()
	in.AppendOnly, in.Replace = true, true
	if rec := call("/v1/backup/password-saved", BackupPasswordInput{Reason: "Saved"}); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	if rec := call("/v1/backup/open", in); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || !got.Target.AppendOnly || got.Lock == nil {
		t.Fatalf("open: %d %s", rec.Code, rec.Body)
	}
}

// Storage this server can only add to needs a folder of its own. One that
// is or holds a home, or that the system or a web server reads, is refused
// before anything is asked of the storage. The panel's form reads the same
// table (web/src/lib/site-backups-api.test.mjs). SFTP storage takes them
// all, as before.
func TestAddOnlyStorageNeedsAFolderOfItsOwn(t *testing.T) {
	raw, err := os.ReadFile("testdata/add-only-folders.json")
	var table struct {
		User           string
		Taken, Refused []string
	}
	if err != nil || json.Unmarshal(raw, &table) != nil || len(table.Taken) == 0 || len(table.Refused) == 0 {
		t.Fatal("the table cannot be read", err)
	}
	s, f := backupStore(t)
	f.lock = BackupLock{State: Locked}
	ctx := context.Background()
	in := lockedInput()
	in.User = table.User
	refused := func(err error, why string) bool {
		var failed *BackupError
		return errors.As(err, &failed) && failed.Step == "not_locked" && strings.HasPrefix(failed.Detail, why+": ")
	}
	for _, in.Path = range table.Refused {
		if _, err := s.setBackupTarget(ctx, in, "admin"); !refused(err, "folder") {
			t.Errorf("%s: %v", in.Path, err)
		}
		open := BackupOpenInput{Host: in.Host, Port: in.Port, User: in.User, Path: in.Path, KnownHosts: in.KnownHosts, AppendOnly: true, Password: strings.Repeat("P", 43), Reason: "Open"}
		if _, err := s.openBackupTarget(ctx, open, "admin"); !refused(err, "folder") {
			t.Errorf("open %s: %v", in.Path, err)
		}
	}
	root := lockedInput()
	root.User = "root"
	if _, err := s.setBackupTarget(ctx, root, "admin"); !refused(err, "root") {
		t.Errorf("as root: %v", err)
	}
	if got, err := s.backupStatus(ctx); err != nil || got.Configured {
		t.Fatalf("a refused storage was saved: %+v %v", got, err)
	}
	for _, in.Path = range table.Taken {
		if _, err := s.setBackupTarget(ctx, in, "admin"); err != nil {
			t.Errorf("%s: %v", in.Path, err)
		}
	}
	plain := targetInput()
	for _, plain.Path = range table.Refused {
		if _, err := s.setBackupTarget(ctx, plain, "admin"); err != nil {
			t.Errorf("SFTP in %s: %v", plain.Path, err)
		}
	}
}

// Storage saved before its folder was refused is never called Locked.
func TestASavedFolderThatIsRefusedIsNotLocked(t *testing.T) {
	s, f := backupStore(t)
	f.lock = BackupLock{State: Locked}
	ctx := context.Background()
	if _, err := s.setBackupTarget(ctx, lockedInput(), "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.updateTarget(func(cur storedTarget, _ bool) (storedTarget, error) {
		cur.Target.Path = "/home/" + cur.Target.User
		return cur, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.backupStatus(ctx); err != nil || got.Lock.State != NotLocked || got.Lock.Why != "folder" {
		t.Fatalf("status: %+v %v", got.Lock, err)
	}
	if got, err := s.checkBackupLock(ctx, BackupLockInput{Reason: "Check"}, "admin"); err != nil || got.Lock.State != NotLocked || got.Lock.Why != "folder" {
		t.Fatalf("check: %+v %v", got.Lock, err)
	}
}

// The host keys (and for Open the password) are in place when the storage
// has opened, so the storage is saved before its size is read: a broker that
// stops while it reads must not wake up with the old storage and new keys.
func TestNewStorageIsSavedBeforeItIsMeasured(t *testing.T) {
	s, f := backupStore(t)
	f.lock, f.stored = BackupLock{State: Locked}, &BackupStored{Bytes: 5, Backups: 1}
	ctx := context.Background()
	in := lockedInput()
	measured := 0
	f.measuring = func() {
		measured++
		if got, found, err := s.target(); err != nil || !found || got.Target.Path != in.Path || got.Lock == nil || got.Lock.State != Locked {
			t.Errorf("measured before %s was saved: %+v %v %v", in.Path, got.Target, found, err)
		}
	}
	got, err := s.setBackupTarget(ctx, in, "admin")
	if err != nil || got.Password == "" || got.Status.Lock.Stored == nil || got.Status.Lock.Stored.Bytes != 5 {
		t.Fatalf("set-up: %+v %v", got, err)
	}
	if _, err := s.confirmBackupPassword(ctx, BackupPasswordInput{Reason: "Saved"}, "admin"); err != nil {
		t.Fatal(err)
	}
	in.Path = "/srv/backups/opened"
	open, err := s.openBackupTarget(ctx, BackupOpenInput{Host: in.Host, Port: in.Port, User: in.User, Path: in.Path, KnownHosts: in.KnownHosts, AppendOnly: true, Password: strings.Repeat("P", 43), Replace: true, Reason: "Open"}, "admin")
	if err != nil || open.Lock.Stored == nil || open.Lock.Stored.Bytes != 5 {
		t.Fatalf("open: %+v %v", open.Lock, err)
	}
	if measured != 2 {
		t.Fatalf("measured %d times", measured)
	}
	// What was true of the same storage stays when it is saved again and
	// cannot be read.
	f.stored = nil
	if got, err = s.setBackupTarget(ctx, in, "admin"); err != nil || got.Status.Lock.Stored == nil {
		t.Fatalf("saved again: %+v %v", got.Status.Lock, err)
	}
}

// A storage found Not locked stays so until a check finds it Locked: a
// check that did not get through, and saving the same storage again, say
// nothing else.
func TestNotLockedStandsUntilLocked(t *testing.T) {
	s, f := backupStore(t)
	ctx := context.Background()
	f.lock = BackupLock{State: Locked}
	if _, err := s.setBackupTarget(ctx, lockedInput(), "admin"); err != nil {
		t.Fatal(err)
	}
	check := func(state, why string) *BackupLock {
		t.Helper()
		f.lock = BackupLock{State: state, Why: why}
		got, err := s.checkBackupLock(ctx, BackupLockInput{Reason: "Check"}, "admin")
		if err != nil || got.Lock.State != state {
			t.Fatalf("%s: %+v %v", state, got.Lock, err)
		}
		return got.Lock
	}
	if got := check(LockUnknown, "timeout"); got.NotLockedAt != nil || got.CanDelete() {
		t.Fatalf("not known after locked: %+v", got)
	}
	open := check(NotLocked, "deleted")
	if open.NotLockedAt == nil || !open.NotLockedAt.Equal(*open.CheckedAt) || open.LockedAt == nil || !open.CanDelete() {
		t.Fatalf("not locked: %+v", open)
	}
	for range 2 {
		if got := check(LockUnknown, "timeout"); got.NotLockedAt == nil || !got.NotLockedAt.Equal(*open.CheckedAt) || !got.CanDelete() {
			t.Fatalf("not known after not locked: %+v", got)
		}
	}
	f.lock = BackupLock{State: LockUnknown, Why: "connect"}
	if got, err := s.setBackupTarget(ctx, lockedInput(), "admin"); err != nil || !got.Status.Lock.CanDelete() {
		t.Fatalf("saved again: %+v %v", got.Status.Lock, err)
	}
	if got := check(Locked, ""); got.NotLockedAt != nil || got.CanDelete() {
		t.Fatalf("locked again: %+v", got)
	}
	// A record from before the time was kept.
	at := time.Now().Add(-time.Hour)
	if got := (BackupLock{State: LockUnknown}).after(&BackupLock{State: NotLocked, CheckedAt: &at}); !got.CanDelete() {
		t.Fatalf("an older record: %+v", got)
	}
}
