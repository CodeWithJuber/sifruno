package sitebackups

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	// Europe/Berlin for the nights the clocks change, wherever the tests run.
	_ "time/tzdata"

	"sifruno/internal/dbhost"
	"sifruno/internal/hostaccounts"
)

type fakeBroker struct {
	mu         sync.Mutex
	accounts   []hostaccounts.Account
	configured bool
	target     *hostaccounts.BackupTarget // where backups go once SetBackupTarget or OpenBackupTarget was asked
	madeNew    bool                       // SetBackupTarget made the repository
	statusErr  error
	// notReady: the backup tools cannot run (restic missing, or not the
	// version the panel was built for), so the status says ready false.
	notReady  bool
	calls     []string
	backupErr error
	drill     hostaccounts.DrillResult
	restoreIn []hostaccounts.RestoreInput
	// What opening storage and restoring an old website's backup answer.
	openErr error
	openIn  hostaccounts.BackupOpenInput
	oldIn   []hostaccounts.OldRestoreInput
	oldErr  error
	config  string
	// copyErr is a server copy's answer.
	copyErr error
	lock    *hostaccounts.BackupLock // of add-only storage
	lockErr error
	// hang names a site (by its id's first letter) whose backup waits until
	// its context ends, or "server" for the server copy; during runs before
	// a backup is answered.
	hang   string
	during func(id string)
}

func (b *fakeBroker) record(call string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, call)
}
func (b *fakeBroker) List(context.Context) ([]hostaccounts.Account, error) {
	return slices.Clone(b.accounts), nil
}
func (b *fakeBroker) BackupStatus(context.Context) (hostaccounts.BackupStatus, error) {
	return hostaccounts.BackupStatus{Ready: !b.notReady, Configured: b.configured, Target: b.target, Lock: b.lock}, b.statusErr
}
func (b *fakeBroker) CheckBackupLock(_ context.Context, in hostaccounts.BackupLockInput, actor string) (hostaccounts.BackupStatus, error) {
	b.record("lock check " + actor)
	return hostaccounts.BackupStatus{Ready: true, Configured: true, Target: b.target, Lock: b.lock}, b.lockErr
}
func (b *fakeBroker) SetBackupTarget(_ context.Context, in hostaccounts.BackupTargetInput, _ string) (hostaccounts.BackupTargetResult, error) {
	if b.openErr != nil {
		return hostaccounts.BackupTargetResult{}, b.openErr
	}
	b.target = &hostaccounts.BackupTarget{Host: in.Host, Port: in.Port, User: in.User, Path: in.Path, AppendOnly: in.AppendOnly, HostKeys: []string{in.KnownHosts}}
	return hostaccounts.BackupTargetResult{Status: hostaccounts.BackupStatus{Ready: true, Configured: true, Target: b.target}, Initialized: b.madeNew}, nil
}
func (b *fakeBroker) OpenBackupTarget(_ context.Context, in hostaccounts.BackupOpenInput, _ string) (hostaccounts.BackupStatus, error) {
	b.openIn = in
	if b.openErr != nil {
		return hostaccounts.BackupStatus{}, b.openErr
	}
	b.configured = true
	b.target = &hostaccounts.BackupTarget{Host: in.Host, Port: in.Port, User: in.User, Path: in.Path, AppendOnly: in.AppendOnly, HostKeys: []string{in.KnownHosts}}
	return hostaccounts.BackupStatus{Ready: true, Configured: true, PasswordSaved: true, Target: b.target}, nil
}
func (b *fakeBroker) OldWebsites(context.Context) ([]hostaccounts.OldWebsite, error) {
	return nil, nil
}
func (b *fakeBroker) RestoreOldWebsite(_ context.Context, id string, in hostaccounts.OldRestoreInput, _ string) (hostaccounts.OldRestoreResult, error) {
	b.record("restore-old " + id[:1])
	b.mu.Lock()
	b.oldIn = append(b.oldIn, in)
	b.mu.Unlock()
	return hostaccounts.OldRestoreResult{Snapshot: in.Snapshot, Databases: in.Databases, Config: b.config}, b.oldErr
}
func (b *fakeBroker) ShowBackupPassword(context.Context, hostaccounts.BackupPasswordInput, string) (hostaccounts.BackupPassword, error) {
	return hostaccounts.BackupPassword{}, hostaccounts.ErrConflict
}
func (b *fakeBroker) ConfirmBackupPassword(context.Context, hostaccounts.BackupPasswordInput, string) (hostaccounts.BackupStatus, error) {
	return hostaccounts.BackupStatus{Ready: true, Configured: b.configured, PasswordSaved: true}, nil
}
func (b *fakeBroker) BackupAccount(ctx context.Context, id string, in hostaccounts.BackupInput, actor string) (hostaccounts.Snapshot, error) {
	b.record("backup " + id[:1] + " [" + strings.Join(in.Databases, ",") + "] " + actor)
	if b.during != nil {
		b.during(id)
	}
	if b.hang == id[:1] {
		<-ctx.Done()
	}
	if ctx.Err() != nil {
		return hostaccounts.Snapshot{}, ctx.Err()
	}
	if b.backupErr != nil {
		return hostaccounts.Snapshot{}, b.backupErr
	}
	return hostaccounts.Snapshot{ID: strings.Repeat("e", 64)}, nil
}
func (b *fakeBroker) ListBackups(context.Context, string) ([]hostaccounts.Snapshot, error) {
	return nil, nil
}
func (b *fakeBroker) RestoreAccount(_ context.Context, id string, in hostaccounts.RestoreInput, _ string) (hostaccounts.RestoreResult, error) {
	b.record("restore " + id[:1])
	b.mu.Lock()
	b.restoreIn = append(b.restoreIn, in)
	b.mu.Unlock()
	return hostaccounts.RestoreResult{}, nil
}
func (b *fakeBroker) DrillAccount(ctx context.Context, id string, _ hostaccounts.DrillInput, _ string) (hostaccounts.DrillResult, error) {
	b.record("drill " + id[:1])
	if b.during != nil {
		b.during("drill")
	}
	if ctx.Err() != nil {
		return hostaccounts.DrillResult{}, ctx.Err()
	}
	d := b.drill
	d.AccountID = id
	return d, nil
}
func (b *fakeBroker) PruneBackups(ctx context.Context, _ hostaccounts.PruneInput, _ string) (hostaccounts.PruneResult, error) {
	b.record("prune")
	if b.during != nil {
		b.during("prune")
	}
	if ctx.Err() != nil {
		return hostaccounts.PruneResult{}, ctx.Err()
	}
	return hostaccounts.PruneResult{Removed: 3}, nil
}
func (b *fakeBroker) BackupServer(ctx context.Context, _ hostaccounts.ServerCopyInput, actor string) (hostaccounts.ServerCopy, error) {
	b.record("server copy " + actor)
	if b.during != nil {
		b.during("server")
	}
	if b.hang == "server" {
		<-ctx.Done()
	}
	if ctx.Err() != nil {
		return hostaccounts.ServerCopy{}, ctx.Err()
	}
	if b.copyErr != nil {
		return hostaccounts.ServerCopy{}, b.copyErr
	}
	return hostaccounts.ServerCopy{ID: strings.Repeat("c", 64), Bytes: 4096, ThisServer: true}, nil
}

type fakeRegistry map[string][]string

func (r fakeRegistry) ListDatabases(_ context.Context, owner string) ([]dbhost.Database, error) {
	out := []dbhost.Database{}
	for _, name := range r[owner] {
		out = append(out, dbhost.Database{Name: name, Owner: owner})
	}
	// An entry recorded for another owner is never used, whatever the
	// registry answered.
	out = append(out, dbhost.Database{Name: owner + "_stolen", Owner: "someone"})
	return out, nil
}

func site(id, user string, live bool) hostaccounts.Account {
	a := hostaccounts.Account{ID: strings.Repeat(id, 32), Username: user, Domain: user + ".example", State: "active", Revision: 3}
	if live {
		a.Web = hostaccounts.WebState{PHPVersion: "8.3", QuotaMiB: 1024}
	}
	return a
}

func testManager(t *testing.T, b *fakeBroker) (*Manager, *time.Time) {
	t.Helper()
	m, err := Open(filepath.Join(t.TempDir(), "site-backups.json"), b, fakeRegistry{"alpha": {"alpha_wp"}, "beta": {"beta_wp", "beta_shop"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 23, 2, 0, 0, 0, time.UTC) // a Monday
	m.loc = time.UTC
	m.now = func() time.Time { return now }
	return m, &now
}

func TestNightlyBackupsPruneAndDrillRotation(t *testing.T) {
	b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("b", "beta", true), site("a", "alpha", true), site("c", "gamma", false)}, drill: hostaccounts.DrillResult{Passed: true, Files: 9, Subset: "1/8"}}
	m, now := testManager(t, b)
	ctx := context.Background()
	m.RunDue(ctx, *now)
	if len(b.calls) != 0 {
		t.Fatalf("ran before 02:30: %q", b.calls)
	}
	*now = now.Add(31 * time.Minute)
	m.RunDue(ctx, *now)
	want := []string{"backup a [alpha_wp] scheduler", "backup b [beta_shop,beta_wp] scheduler", "prune", "drill a"}
	if !slices.Equal(b.calls, want) {
		t.Fatalf("first night:\n got %q\nwant %q", b.calls, want)
	}
	m.RunDue(ctx, now.Add(2*time.Hour))
	if len(b.calls) != len(want) {
		t.Fatalf("ran twice in one night: %q", b.calls)
	}
	server := m.Server()
	if server.LastDrill == nil || !server.LastDrill.Passed || server.LastDrill.Domain != "alpha.example" || server.LastPrune == nil || server.LastPrune.Removed != 3 {
		t.Fatalf("server results %+v %+v", server.LastDrill, server.LastPrune)
	}
	if got := m.Site(strings.Repeat("a", 32)); got.LastBackup == nil || got.LastBackup.Status != "succeeded" || got.Running != nil {
		t.Fatalf("site after the night %+v", got)
	}
	// The next night of the same week backs up only.
	b.calls = nil
	*now = now.Add(24 * time.Hour)
	m.RunDue(ctx, *now)
	if !slices.Equal(b.calls, []string{"backup a [alpha_wp] scheduler", "backup b [beta_shop,beta_wp] scheduler"}) {
		t.Fatalf("second night %q", b.calls)
	}
	// A new week prunes again and drills the next site in turn.
	b.calls = nil
	*now = now.Add(6 * 24 * time.Hour)
	m.RunDue(ctx, *now)
	if !slices.Equal(b.calls[2:], []string{"prune", "drill b"}) {
		t.Fatalf("next week %q", b.calls)
	}
	// The state survives a restart: the same night does not run again.
	again, err := Open(m.path, b, fakeRegistry{})
	if err != nil {
		t.Fatal(err)
	}
	again.loc, again.now = time.UTC, m.now
	b.calls = nil
	again.RunDue(ctx, *now)
	if len(b.calls) != 0 || again.Server().LastDrill.AccountID != strings.Repeat("b", 32) {
		t.Fatalf("after a restart %q", b.calls)
	}
}

// A preview of a pull request is an account like any other, and the nights
// leave it out.
func TestTheNightLeavesPreviewsOut(t *testing.T) {
	b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("b", "beta", true), site("a", "alpha", true)}, drill: hostaccounts.DrillResult{Passed: true, Files: 9, Subset: "1/8"}}
	m, now := testManager(t, b)
	m.LeaveOut(func(a hostaccounts.Account) bool { return a.ID == strings.Repeat("a", 32) })
	*now = now.Add(31 * time.Minute)
	m.RunDue(context.Background(), *now)
	if want := []string{"backup b [beta_shop,beta_wp] scheduler", "prune", "drill b"}; !slices.Equal(b.calls, want) {
		t.Fatalf("the night: %q, want %q", b.calls, want)
	}
	if m.st.LastNightlyRun == "" {
		t.Fatal("the night never ends")
	}
}

// A panel stopped during the night goes on with the sites not yet done
// when it is back; the weekly work waits until every site is done.
func TestANightResumesAfterARestart(t *testing.T) {
	b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true), site("b", "beta", true)}, drill: hostaccounts.DrillResult{Passed: true}}
	m, now := testManager(t, b)
	*now = now.Add(time.Hour)
	ctx, stop := context.WithCancel(context.Background())
	b.during = func(id string) {
		if id[:1] == "b" {
			stop() // the panel stops while beta's backup runs
		}
	}
	m.RunDue(ctx, *now)
	if !slices.Equal(b.calls, []string{"backup a [alpha_wp] scheduler", "backup b [beta_shop,beta_wp] scheduler"}) {
		t.Fatalf("before the stop %q", b.calls)
	}
	again, err := Open(m.path, b, fakeRegistry{"alpha": {"alpha_wp"}, "beta": {"beta_wp", "beta_shop"}})
	if err != nil {
		t.Fatal(err)
	}
	if again.st.LastNightly != "" || again.st.Sites[strings.Repeat("a", 32)].Nightly != "2026-11-23" || again.st.Sites[strings.Repeat("b", 32)].Nightly != "" {
		t.Fatalf("state after the stop: %+v a=%+v b=%+v", again.st, again.st.Sites[strings.Repeat("a", 32)], again.st.Sites[strings.Repeat("b", 32)])
	}
	again.loc, again.now = time.UTC, m.now
	b.calls, b.during = nil, nil
	again.RunDue(context.Background(), *now)
	if !slices.Equal(b.calls, []string{"backup b [beta_shop,beta_wp] scheduler", "prune", "drill a"}) {
		t.Fatalf("after the restart %q", b.calls)
	}
	b.calls = nil
	again.RunDue(context.Background(), now.Add(time.Hour))
	if len(b.calls) != 0 || again.st.LastNightly != "2026-11-23" {
		t.Fatalf("the night ran again %q", b.calls)
	}
}

// weekly answers only the week's own work of the calls so far.
func (b *fakeBroker) weekly() []string {
	return slices.DeleteFunc(slices.Clone(b.calls), func(c string) bool { return strings.HasPrefix(c, "backup ") })
}

// The week's clean-up and restore drill count as done once they have ended. One
// that the panel's stop cut off runs again the next night, and nobody reads of a
// failure that was none.
func TestWeeklyWorkThatWasCutOffRunsAgain(t *testing.T) {
	for _, c := range []struct {
		during        string
		first, second []string
	}{
		{"prune", []string{"prune"}, []string{"prune", "drill a"}},
		// The next site has its turn then.
		{"drill", []string{"prune", "drill a"}, []string{"drill b"}},
	} {
		// The panel is stopped in order, or the server goes off: then the state
		// is what was on the disk at that moment.
		for _, crash := range []bool{false, true} {
			b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true), site("b", "beta", true)}, drill: hostaccounts.DrillResult{Passed: true}}
			m, now := testManager(t, b)
			*now = now.Add(time.Hour)
			ctx, stop := context.WithCancel(context.Background())
			path := m.path
			b.during = func(what string) {
				if what != c.during {
					return
				}
				if crash {
					disk, err := os.ReadFile(m.path)
					if err != nil {
						t.Fatal(err)
					}
					path = filepath.Join(t.TempDir(), "state.json")
					if err := os.WriteFile(path, disk, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				stop()
			}
			m.RunDue(ctx, *now)
			if !slices.Equal(b.weekly(), c.first) {
				t.Fatalf("%s, crash %v: %q", c.during, crash, b.weekly())
			}
			again, err := Open(path, b, fakeRegistry{})
			if err != nil {
				t.Fatal(err)
			}
			again.loc, again.now = time.UTC, m.now
			if s := again.Server(); c.during == "prune" && s.LastPrune != nil || s.LastDrill != nil {
				t.Errorf("%s, crash %v: a failure is recorded: %+v %+v", c.during, crash, s.LastPrune, s.LastDrill)
			}
			b.calls, b.during = nil, nil
			*now = now.Add(24 * time.Hour)
			again.RunDue(context.Background(), *now)
			if !slices.Equal(b.weekly(), c.second) || !again.Server().LastPrune.Passed || !again.Server().LastDrill.Passed {
				t.Errorf("%s, crash %v, the next night: %q", c.during, crash, b.weekly())
			}
			b.calls = nil
			*now = now.Add(24 * time.Hour)
			if again.RunDue(context.Background(), *now); len(b.weekly()) != 0 {
				t.Errorf("%s, crash %v, twice in one week: %q", c.during, crash, b.weekly())
			}
		}
	}
}

// Work that stops the server each time is not begun every night: three times a
// week, and again the week after.
func TestWeeklyWorkThatNeverEndsIsBegunThreeTimesAWeek(t *testing.T) {
	b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true)}}
	m, now := testManager(t, b) // a Monday
	*now = now.Add(time.Hour)
	starts := 0
	for night := range 8 {
		ctx, stop := context.WithCancel(context.Background())
		b.during = func(what string) {
			if what == "prune" {
				starts++
				stop()
			}
		}
		m.RunDue(ctx, *now)
		stop()
		if want := []int{1, 2, 3, 3, 3, 3, 3, 4}[night]; starts != want {
			t.Fatalf("night %d: begun %d times, want %d", night+1, starts, want)
		}
		*now = now.Add(24 * time.Hour)
	}
}

// A website a person is working on leaves the week's drill to the next night.
func TestWeeklyDrillOfABusySiteWaits(t *testing.T) {
	b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true)}, drill: hostaccounts.DrillResult{Passed: true}}
	m, now := testManager(t, b)
	*now = now.Add(time.Hour)
	b.during = func(what string) {
		if what == "prune" {
			if _, err := m.begin(strings.Repeat("a", 32), "restore", "admin"); err != nil {
				t.Fatal(err)
			}
		}
	}
	m.RunDue(context.Background(), *now)
	m.end(strings.Repeat("a", 32), nil)
	b.calls, b.during = nil, nil
	*now = now.Add(24 * time.Hour)
	m.RunDue(context.Background(), *now)
	if !slices.Equal(b.weekly(), []string{"drill a"}) {
		t.Fatalf("the next night: %q", b.weekly())
	}
}

// A site whose backup hangs is given up after the site limit, counts as
// done for the night, and the next site goes on.
func TestAHangingSiteDoesNotHoldUpTheNight(t *testing.T) {
	b := &fakeBroker{configured: true, hang: "a", accounts: []hostaccounts.Account{site("a", "alpha", true), site("b", "beta", true)}, drill: hostaccounts.DrillResult{Passed: true}}
	m, now := testManager(t, b)
	m.siteLimit = 50 * time.Millisecond
	if SiteLimit <= 2*time.Hour {
		t.Fatal("the panel must wait longer than the broker's own two-hour limit")
	}
	*now = now.Add(time.Hour)
	m.RunDue(context.Background(), *now)
	if !slices.Equal(b.calls, []string{"backup a [alpha_wp] scheduler", "backup b [beta_shop,beta_wp] scheduler", "prune", "drill a"}) {
		t.Fatalf("night %q", b.calls)
	}
	if got := m.Site(strings.Repeat("a", 32)).LastBackup; got == nil || got.Status != "failed" {
		t.Fatalf("the hanging site's result %+v", got)
	}
	if got := m.Site(strings.Repeat("b", 32)).LastBackup; got == nil || got.Status != "succeeded" || m.st.LastNightly != "2026-11-23" {
		t.Fatalf("the next site's result %+v", got)
	}
}

// The next night starts with the site that waited longest: never backed up
// first, then the oldest end, so a site a long night did not reach is not
// left last again.
func TestNightlyOrderStartsWithTheLongestWaiting(t *testing.T) {
	b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true), site("b", "beta", true), site("c", "gamma", true)}}
	m, now := testManager(t, b)
	m.st.LastPruneWeek, m.st.LastDrillWeek = isoWeek(*now), isoWeek(*now)
	m.st.Sites[strings.Repeat("a", 32)] = &siteState{Nightly: "2026-11-22", NightlyEnded: time.Date(2026, 11, 22, 3, 0, 0, 0, time.UTC)}
	m.st.Sites[strings.Repeat("b", 32)] = &siteState{Nightly: "2026-11-21", NightlyEnded: time.Date(2026, 11, 21, 4, 0, 0, 0, time.UTC)}
	m.RunDue(context.Background(), now.Add(time.Hour))
	if !slices.Equal(b.calls, []string{"backup c [] scheduler", "backup b [beta_shop,beta_wp] scheduler", "backup a [alpha_wp] scheduler"}) {
		t.Fatalf("order %q", b.calls)
	}
}

func TestNothingRunsWithoutStorage(t *testing.T) {
	b := &fakeBroker{accounts: []hostaccounts.Account{site("a", "alpha", true)}}
	m, now := testManager(t, b)
	m.RunDue(context.Background(), now.Add(time.Hour))
	if len(b.calls) != 0 || m.st.LastNightly != "2026-11-23" {
		t.Fatalf("ran without storage: %q", b.calls)
	}
}

// When the backup tools cannot run, the night still backs up each site, and
// each backup fails as the account service refuses it: every site the night
// covers, suspended ones included, then has a failed last backup, which the
// Websites list carries to the site's customer in plain words.
func TestANightWithoutBackupToolsRecordsEachSiteAsFailed(t *testing.T) {
	suspended := site("b", "beta", true)
	suspended.State = "suspended"
	b := &fakeBroker{configured: true, notReady: true, backupErr: hostaccounts.ErrUnavailable, accounts: []hostaccounts.Account{site("a", "alpha", true), suspended, site("c", "gamma", false)}}
	m, now := testManager(t, b)
	m.RunDue(context.Background(), now.Add(31*time.Minute))
	for _, id := range []string{"a", "b"} {
		got := WebsiteResult(m.Site(strings.Repeat(id, 32)).LastBackup)
		if got == nil || got.Status != "failed" || got.Actor != "scheduler" || got.Message != "The server's backup tools could not run, so nothing was backed up." || !strings.Contains(got.Detail, "run the installer again") {
			t.Fatalf("site %s after the night: %+v", id, got)
		}
	}
	// A site the night does not cover (no PHP version) has no record.
	if got := m.Site(strings.Repeat("c", 32)).LastBackup; got != nil {
		t.Fatalf("site c %+v", got)
	}
	if m.st.LastNightly != "2026-11-23" {
		t.Fatalf("the night is not done: %q", m.st.LastNightly)
	}
}

func TestJobsOnePerSiteAndFailuresExplained(t *testing.T) {
	b := &fakeBroker{configured: true, backupErr: &hostaccounts.BackupError{Step: "connect", Detail: "ssh: connect to host backup.example.test port 22: Connection refused"}}
	m, _ := testManager(t, b)
	a := site("a", "alpha", true)
	m.mu.Lock()
	m.running[a.ID] = BackupJob{Kind: "drill"}
	m.mu.Unlock()
	if _, err := m.BackUpNow(t.Context(), a, "local-operator"); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second job: %v", err)
	}
	m.mu.Lock()
	delete(m.running, a.ID)
	m.mu.Unlock()
	if _, err := m.BackUpNow(t.Context(), a, "local-operator"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	got := m.Site(a.ID).LastBackup
	if got == nil || got.Status != "failed" || got.Step != "connect" || !strings.Contains(got.Message, "could not reach the backup storage server") || !strings.Contains(got.Detail, "Connection refused") || got.Actor != "local-operator" {
		t.Fatalf("failed backup %+v", got)
	}
	// A database restore names the backup's databases that are still the
	// site's; one with none of them is refused before the broker.
	snap := hostaccounts.Snapshot{ID: strings.Repeat("d", 64), Databases: []string{"alpha_wp", "alpha_old"}}
	if _, err := m.Restore(context.Background(), a, snap, "both", "local-operator", false); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if in := b.restoreIn[0]; !in.Files || !slices.Equal(in.Databases, []string{"alpha_wp"}) || in.ExpectedRevision != 3 {
		t.Fatalf("restore input %+v", in)
	}
	if got := m.Site(a.ID).LastRestore; got == nil || got.Status != "succeeded" || got.What != "both" {
		t.Fatalf("restore result %+v", got)
	}
	if _, err := m.Restore(context.Background(), a, hostaccounts.Snapshot{ID: snap.ID, Databases: []string{"alpha_old"}}, "database", "local-operator", false); !errors.Is(err, ErrNoDatabase) {
		t.Fatalf("no current database in the backup: %v", err)
	}
}

// A customer's restore: the website as it is now is backed up first, and
// nothing is restored when that backup fails.
func TestRestoreBacksUpFirst(t *testing.T) {
	b := &fakeBroker{configured: true}
	m, _ := testManager(t, b)
	a := site("a", "alpha", true)
	snap := hostaccounts.Snapshot{ID: strings.Repeat("d", 64), Databases: []string{"alpha_wp"}}
	const who = "customer:bakery"
	b.during = func(string) {
		if r := m.Site(a.ID).Running; r == nil || r.Kind != "restore" || r.Actor != who {
			t.Errorf("while it is backed up first: %+v", r)
		}
	}
	if _, err := m.Restore(context.Background(), a, snap, "both", who, true); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if want := []string{"backup a [alpha_wp] " + who, "restore a"}; !slices.Equal(b.calls, want) {
		t.Fatalf("calls %q, want %q", b.calls, want)
	}
	got := m.Site(a.ID)
	if r := got.LastRestore; r == nil || r.Status != "succeeded" || r.Snapshot != snap.ID || r.Before != strings.Repeat("e", 64) || r.BeforeFailed || !strings.Contains(r.Message, "kept as a backup") {
		t.Fatalf("restore result %+v", r)
	}
	if r := got.LastBackup; r == nil || r.Status != "succeeded" || r.Snapshot != strings.Repeat("e", 64) {
		t.Fatalf("the backup before it %+v", r)
	}

	b.calls, b.backupErr = nil, &hostaccounts.BackupError{Step: "connect", Detail: "Connection refused"}
	if _, err := m.Restore(context.Background(), a, snap, "both", who, true); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if len(b.calls) != 1 || len(b.restoreIn) != 1 {
		t.Fatalf("a restore after a failed backup: %q, %d restores", b.calls, len(b.restoreIn))
	}
	got = m.Site(a.ID)
	if got.Running != nil || got.LastBackup.Status != "failed" {
		t.Fatalf("after a failed backup %+v", got)
	}
	r := got.LastRestore
	if r.Status != "failed" || !r.BeforeFailed || r.Before != "" || r.Step != "connect" || !strings.HasPrefix(r.Message, "Nothing was restored") {
		t.Fatalf("restore result %+v", r)
	}
	if words := WebsiteResult(r); words.Message != "Nothing was restored, because the backup of the website as it is now, which is made first, failed. The backup storage server could not be reached, so nothing was backed up." || !strings.Contains(words.Detail, "Connection refused") {
		t.Fatalf("on the website's tab %+v", words)
	}
	// An admin's restore goes straight to it, as before.
	b.calls, b.backupErr = nil, nil
	b.during = nil
	if _, err := m.Restore(context.Background(), a, snap, "files", "admin:owner", false); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if r := m.Site(a.ID).LastRestore; !slices.Equal(b.calls, []string{"restore a"}) || r.Before != "" || strings.Contains(r.Message, "kept as a backup") {
		t.Fatalf("an admin's restore: %q %+v", b.calls, r)
	}
}

func TestExplain(t *testing.T) {
	for _, c := range []struct {
		err  error
		kind string
		want string
	}{
		{&hostaccounts.BackupError{Step: "target"}, "backup", "Backup storage is not set up, so nothing was backed up. Set it up under Backups, then try again."},
		{&hostaccounts.BackupError{Step: "database", Detail: "The database alpha_wp has triggers, which run as a named MariaDB user. Backups cover tables and their rows only, so this database cannot be backed up yet. If the website does not use them, remove them, then back up again."}, "backup",
			"Nothing was backed up. The database alpha_wp has triggers, which run as a named MariaDB user. Backups cover tables and their rows only, so this database cannot be backed up yet. If the website does not use them, remove them, then back up again."},
		{&hostaccounts.BackupError{Step: "database", Detail: "ERROR 2002 (HY000): Can't connect"}, "backup", "MariaDB did not answer"},
		{&hostaccounts.BackupError{Step: "database", Detail: "The database alpha_wp does not exist on this server, so it cannot be restored into."}, "restore", "The site was not changed. The database alpha_wp does not exist on this server, so it cannot be restored into."},
		{hostaccounts.ErrRecovery, "backup", "Nothing changed. Check its log (journalctl -u sifruno-broker), put it right, then try again."},
		{hostaccounts.ErrNotFound, "restore", "It may have been deleted: reload the page to see the websites as they are now."},
		{&hostaccounts.BackupError{Step: "space", Detail: "The backup needs up to 3.0 GiB of disk to restore."}, "restore", "There is not enough free disk space on this server, so the site was not changed. The backup needs up to 3.0 GiB"},
		{&hostaccounts.BackupError{Step: "space"}, "drill", "so the drill could not finish. Free up disk space"},
		{&hostaccounts.BackupError{Step: "compare"}, "drill", "did not match the backup's own file list"},
		{&hostaccounts.BackupError{Step: "import"}, "restore", "may be partly restored"},
		{hostaccounts.ErrUnavailable, "backup", "Run the installer again"},
		{&registryError{errors.New("socket")}, "backup", "registry"},
	} {
		if got, _, _ := Explain(c.err, c.kind); !strings.Contains(got, c.want) {
			t.Errorf("%v: %q", c.err, got)
		}
	}
}

// Why a website's backups could not be listed is read by its customer as
// well as by an admin: the reason says what happened in plain words and
// names no step, and Technical details hold the step, the admin's step,
// the internal names and the broker's own words.
func TestExplainList(t *testing.T) {
	for _, c := range []struct {
		err       error
		reason    string
		technical []string
	}{
		{&hostaccounts.BackupError{Step: "target", Detail: "no backup storage is set up"}, "Backup storage is not set up, so the backups cannot be listed.", []string{"step: target", "set up backup storage under Backups", "no backup storage is set up"}},
		{&hostaccounts.BackupError{Step: "connect", Detail: "ssh: connect to host backup.example.com port 22: Connection refused"}, "The backup storage server could not be reached, so the backups cannot be listed.", []string{"step: connect", "host key under Backups", "Connection refused"}},
		{&hostaccounts.BackupError{Step: "password", Detail: "The storage path already holds a backup repository that this server's password does not open."}, "The backups in the backup storage were made with another password, so this server cannot read them.", []string{"step: password", "choose an empty folder"}},
		{&hostaccounts.BackupError{Step: "repository", Detail: "Fatal: unable to open config file"}, "The backup storage server answered, but the backups there could not be opened, so the backups cannot be listed.", []string{"step: repository", "restic", "Fatal: unable to open config file"}},
		{&hostaccounts.BackupError{Step: "snapshot", Detail: "restic's snapshot list could not be read"}, "The list of backups could not be read from the backup storage server.", []string{"step: snapshot", "check the storage server", "restic's snapshot list"}},
		{&hostaccounts.BackupError{Step: "space"}, "There is not enough free disk space on this server, so the backups cannot be listed.", []string{"step: space", "free up disk space on the server"}},
		{&hostaccounts.BackupError{Step: "prune", Detail: "lock held"}, "A backup step failed, so the backups cannot be listed.", []string{"step: prune", "lock held"}},
		{hostaccounts.ErrRecovery, "This website's hosting account has an unfinished change that must be checked first, so the backups cannot be listed.", []string{"account service: ", "journalctl -u sifruno-broker"}},
		{hostaccounts.ErrUnavailable, "The server's backup tools could not run, so the backups cannot be listed.", []string{"account service: ", "restic", "run the installer again"}},
		{hostaccounts.ErrNotFound, "This website's hosting account was not found, so its backups cannot be listed. It may have been deleted.", []string{"account service: "}},
		{hostaccounts.ErrConflict, "This website was busy with another change, so the backups cannot be listed.", []string{"account service: "}},
		{hostaccounts.ErrInvalid, "The server refused the request as invalid, so the backups cannot be listed.", []string{"account service: ", "different versions"}},
		{errors.New("context deadline exceeded"), "The server did not answer, so the backups cannot be listed.", []string{"context deadline exceeded"}},
	} {
		reason, technical := ExplainList(c.err)
		if reason != c.reason {
			t.Errorf("%v: reason %q", c.err, reason)
		}
		for _, want := range c.technical {
			if !strings.Contains(technical, want) {
				t.Errorf("%v: technical %q lacks %q", c.err, technical, want)
			}
		}
		// Explain answers the same reason for a list, so snapshots_error
		// says it before the panel reads the technical part as well.
		if message, step, detail := Explain(c.err, "list"); message != reason || !strings.Contains(technical, detail) || (step != "" && !strings.HasPrefix(technical, "step: "+step+"\n")) {
			t.Errorf("%v: Explain %q %q %q", c.err, message, step, detail)
		}
	}
	// The other kinds keep the admin's sentences.
	if got, _, _ := Explain(&hostaccounts.BackupError{Step: "target"}, "backup"); !strings.Contains(got, "Set it up under Backups") {
		t.Errorf("a backup's own message changed: %q", got)
	}
}

// The Backup storage page says when the last nightly backup that ended
// began: the instant RunDue first listed the websites that night with
// backup storage set up, kept in the state file. Only a night that ran with
// backup storage set up counts: a night without storage backs up nothing,
// though it counts as done (LastNightly), so the broker is asked once a
// day. A night that has not ended leaves the last one that did, and a night
// that goes on after a restart began when it was first listed.
func TestServerSaysWhenTheLastEndedNightlyBegan(t *testing.T) {
	b := &fakeBroker{accounts: []hostaccounts.Account{site("a", "alpha", true), site("b", "beta", true)}, drill: hostaccounts.DrillResult{Passed: true}}
	m, now := testManager(t, b)
	m.loc = time.FixedZone("UTC+4", 4*60*60) // 06:00 there: the night is due
	ctx := context.Background()
	if got := m.Server().LastNightlyStartedAt; got != nil {
		t.Fatalf("before any night: %v", got)
	}
	if raw, err := json.Marshal(m.Server()); err != nil || !strings.Contains(string(raw), `"last_nightly_started_at":null`) {
		t.Fatalf("the answer before any night: %s %v", raw, err)
	}
	// No backup storage: the night is done and nothing was backed up.
	m.RunDue(ctx, *now)
	if len(b.calls) != 0 || m.st.LastNightly != "2026-11-23" || m.Server().LastNightlyStartedAt != nil {
		t.Fatalf("a night without storage: calls %q, last night %q, started %v", b.calls, m.st.LastNightly, m.Server().LastNightlyStartedAt)
	}
	// Storage set up; the next night backs up every website and ends. It
	// began when RunDue listed the websites, 06:00 there, not at the
	// nightly time on its date (02:30 there, 22:30 UTC the day before).
	b.configured = true
	*now = now.Add(24 * time.Hour)
	m.RunDue(ctx, *now)
	want := time.Date(2026, 11, 24, 2, 0, 0, 0, time.UTC)
	if got := m.Server().LastNightlyStartedAt; got == nil || !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("after the first night with storage: %v, want %v", got, want)
	}
	if raw, _ := json.Marshal(m.Server()); !strings.Contains(string(raw), `"last_nightly_started_at":"2026-11-24T02:00:00Z"`) {
		t.Fatalf("the answer: %s", raw)
	}
	// The next night stops before it ends: the last ended night stays.
	*now = now.Add(24 * time.Hour)
	began := *now
	stopping, stop := context.WithCancel(ctx)
	b.during = func(id string) {
		if id[:1] == "b" {
			stop()
		}
	}
	m.RunDue(stopping, *now)
	if got := m.Server().LastNightlyStartedAt; got == nil || !got.Equal(want) {
		t.Fatalf("a night that did not end: %v", got)
	}
	// After a restart 25 minutes later the night goes on and ends. It began
	// when it was first listed, before the restart; the state file keeps it.
	again, err := Open(m.path, b, fakeRegistry{})
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(25 * time.Minute)
	again.loc, again.now, b.during = m.loc, m.now, nil
	again.RunDue(ctx, *now)
	if again.st.LastNightly != "2026-11-25" {
		t.Fatalf("the night did not end: %+v", again.st)
	}
	if got := again.Server().LastNightlyStartedAt; got == nil || !got.Equal(began) {
		t.Fatalf("after the night ended: %v, want %v", got, began)
	}
	reopened, err := Open(m.path, b, fakeRegistry{})
	if err != nil {
		t.Fatal(err)
	}
	reopened.loc = m.loc
	if got := reopened.Server().LastNightlyStartedAt; got == nil || !got.Equal(began) {
		t.Fatalf("read back: %v, want %v", got, began)
	}
}

// On the nights the clocks change, the nightly time on the night's date is
// not when the night began. In Europe/Berlin 02:30 comes twice on 25
// October 2026: RunDue lists the websites at the first (CEST, 00:30 UTC),
// where that date's 02:30 reads as the second (CET, 01:30 UTC). On 29 March
// 2026 there is no 02:30: RunDue lists them at 03:00 CEST (01:00 UTC). A
// website made between the two was not listed that night, so the page must
// say the night began when RunDue listed the websites.
func TestTheNightBeganWhenItWasListedOnTheNightsTheClocksChange(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		first time.Time // the first minute the night is due
	}{
		{"25 Oct 2026, the clocks go back", time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC)},
		{"29 Mar 2026, the clocks go forward", time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)},
	} {
		b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true)}, drill: hostaccounts.DrillResult{Passed: true}}
		m, now := testManager(t, b)
		m.loc = berlin
		*now = c.first.Add(-time.Minute)
		m.RunDue(context.Background(), *now)
		if len(b.calls) != 0 {
			t.Fatalf("%s: ran a minute early, at %s: %q", c.name, now.In(berlin).Format("15:04 MST"), b.calls)
		}
		*now = c.first
		m.RunDue(context.Background(), *now)
		if !slices.Contains(b.calls, "backup a [alpha_wp] scheduler") || m.st.LastNightly != c.first.In(berlin).Format("2006-01-02") {
			t.Fatalf("%s: the night did not run and end at %s: %q", c.name, now.In(berlin).Format("15:04 MST"), b.calls)
		}
		if got := m.Server().LastNightlyStartedAt; got == nil || !got.Equal(c.first) {
			t.Errorf("%s: last_nightly_started_at %v, want %s (%s), when the websites were listed", c.name, got, c.first.Format(time.RFC3339), c.first.In(berlin).Format("15:04 MST"))
		}
	}
}

// A state file from a panel older than last_nightly_run has only
// last_nightly, which a night without storage sets too. A website whose
// nightly backup ended that night shows it ran with storage; without one
// the panel does not know, and says no nightly backup has ended yet. A
// state file that kept no start for its last night (older than
// last_nightly_run_started_at) says the nightly time on its date.
func TestAnOlderStateFileKeepsItsLastNightlyWhenAWebsiteHadIt(t *testing.T) {
	for _, c := range []struct {
		name, state string
		want        *time.Time
	}{
		{"a website was backed up that night", `{"version":1,"last_nightly":"2026-11-23","sites":{"` + strings.Repeat("a", 32) + `":{"nightly":"2026-11-23"}}}`, new(time.Date(2026, 11, 23, 2, 30, 0, 0, time.UTC))},
		{"no website was backed up that night", `{"version":1,"last_nightly":"2026-11-23","sites":{"` + strings.Repeat("a", 32) + `":{"nightly":"2026-11-20"}}}`, nil},
		{"no night yet", `{"version":1,"last_nightly":"","sites":{}}`, nil},
		// One that ran with storage but kept no start: the nightly time on
		// its date.
		{"a night ran with storage, with no start kept", `{"version":1,"last_nightly":"2026-11-23","last_nightly_run":"2026-11-23","sites":{}}`, new(time.Date(2026, 11, 23, 2, 30, 0, 0, time.UTC))},
		// A state file that kept when the night began: that instant.
		{"a night ran with storage and its start was kept", `{"version":1,"last_nightly":"2026-11-23","last_nightly_run":"2026-11-23","last_nightly_run_started_at":"2026-11-23T02:41:07Z","sites":{}}`, new(time.Date(2026, 11, 23, 2, 41, 7, 0, time.UTC))},
	} {
		path := filepath.Join(t.TempDir(), "site-backups.json")
		if err := os.WriteFile(path, []byte(c.state), 0600); err != nil {
			t.Fatal(err)
		}
		m, err := Open(path, &fakeBroker{}, fakeRegistry{})
		if err != nil {
			t.Fatal(err)
		}
		m.loc = time.UTC
		got := m.Server().LastNightlyStartedAt
		if (got == nil) != (c.want == nil) || (got != nil && !got.Equal(*c.want)) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TakesNightly is the nightly run's own rule (liveSites): an active or
// suspended hosting account whose PHP version the account service reports.
// Each case is its own account, listed out of ID order, so liveSites must
// both pick and sort them.
func TestTakesNightlyIsTheNightlyRunsRule(t *testing.T) {
	account := func(id, state string, live bool) hostaccounts.Account {
		a := site(id, "user"+id, live)
		a.State = state
		return a
	}
	cases := []struct {
		account hostaccounts.Account
		want    bool
	}{
		{account("e", "active", true), true},
		{account("b", "suspended", true), true},
		{account("a", "active", false), false},
		{account("d", "recovery_required", true), false},
		{account("c", "something_new", true), false},
	}
	all := []hostaccounts.Account{}
	for _, c := range cases {
		if got := TakesNightly(c.account); got != c.want {
			t.Errorf("%s with PHP %q: %v, want %v", c.account.State, c.account.Web.PHPVersion, got, c.want)
		}
		all = append(all, c.account)
	}
	got := liveSites(all)
	ids := []string{}
	for _, a := range got {
		ids = append(ids, a.ID[:1]+":"+a.State)
	}
	if want := []string{"b:suspended", "e:active"}; !slices.Equal(ids, want) {
		t.Fatalf("liveSites %v, want %v", ids, want)
	}
}

// A website waits for its first nightly backup while the nightly backup
// takes it, no backup of it has ended (nightly or Back up now, succeeded
// or failed), and the nights are not late. A night ends only once every
// website in its last listing has a backup that ended (RunDue), so such a
// website was not listed by the last night that ended: the next night
// takes it. The nights are late when neither the night due last (the most
// recent 02:30 that has passed) nor the one before it has ended: then the
// panel cannot say a night will take it, and it no longer waits.
func TestWaitsFirstNightly(t *testing.T) {
	b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true), site("b", "beta", true)}, drill: hostaccounts.DrillResult{Passed: true}}
	m, now := testManager(t, b)
	ctx := context.Background()
	fresh := site("c", "gamma", true)
	repair := site("d", "delta", true)
	repair.State = "recovery_required"
	paused := site("e", "epsilon", true)
	paused.State = "suspended"
	nophp := site("f", "phi", false)
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 11, day, hour, minute, 0, 0, time.UTC) }
	check := func(when string, a hostaccounts.Account, at time.Time, want bool) {
		t.Helper()
		if got := m.WaitsFirstNightly(a, at); got != want {
			t.Errorf("%s: %s (%s) waits %v, want %v", when, a.ID[:1], a.State, got, want)
		}
	}
	// A fresh panel: no night has ended, however long it has run, so a
	// website the nightly backup takes waits for it.
	for _, when := range []time.Time{*now, at(23, 3, 0), at(30, 12, 0)} {
		check("no night yet", fresh, when, true)
		check("no night yet", paused, when, true)
	}
	// Only a website the nightly backup takes waits for it.
	check("no night yet", repair, *now, false)
	check("no night yet", nophp, *now, false)
	// The first night (23 Nov, 02:31) backs up a and b and ends.
	*now = at(23, 2, 31)
	m.RunDue(ctx, *now)
	if m.st.LastNightly != "2026-11-23" {
		t.Fatalf("the night did not end: %+v", m.st)
	}
	for _, id := range []string{"a", "b"} {
		check("backed up by the night", site(id, "x", true), at(23, 9, 0), false)
	}
	// One made since was not listed: it waits for the next night.
	b.accounts = append(b.accounts, fresh)
	check("made after the night", fresh, at(23, 9, 0), true)
	// A backup that ended, even a failed Back up now, is a record: the
	// panel says how it ended, not that one is to come.
	b.backupErr = errors.New("connection refused")
	if _, err := m.BackUpNow(t.Context(), paused, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	b.backupErr = nil
	check("its Back up now failed", paused, at(23, 9, 0), false)
	// The nights are on time while the night due last or the one before it
	// has ended. The 23rd's has.
	for _, c := range []struct {
		name string
		at   time.Time
		want bool
	}{
		{"the evening after the night", at(23, 23, 0), true},
		{"before the next night is due", at(24, 2, 29), true},
		{"the next night is due and still running", at(24, 2, 30), true},
		{"the 24th's night has not ended by the evening", at(24, 23, 0), true},
		{"before the 25th's night is due, the 24th's may still run", at(25, 2, 29), true},
		// Neither the 25th's night, due now, nor the 24th's has ended.
		{"two nights have not ended", at(25, 2, 30), false},
		{"nights stopped a week ago", at(30, 12, 0), false},
	} {
		check(c.name, fresh, c.at, c.want)
	}
	// A night that ends again takes the website; one made after that
	// waits again.
	*now = at(30, 3, 0)
	m.RunDue(ctx, *now)
	check("backed up when the nights went on", fresh, at(30, 9, 0), false)
	check("made after the nights went on", site("g", "gamma2", true), at(30, 9, 0), true)
}

// The nights are counted on the server's clock: at 01:00 UTC on 25 Nov it
// is 05:00 at UTC+4, past that day's 02:30, so the night of the 25th is due
// there, while at UTC it is not.
// A website moved in from another server is made with the move's start
// as its created_at, and its hosting account appears minutes later. A move
// that starts before the night's listing and whose account appears after
// it was not listed that night, whatever its created_at says, so it waits
// for the next night; that night backs it up.
func TestAWebsiteThatAppearsAfterTheListingWaitsWhateverItsCreatedAt(t *testing.T) {
	b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true)}, drill: hostaccounts.DrillResult{Passed: true}}
	m, now := testManager(t, b)
	moved := site("b", "beta", true)
	moved.CreatedAt = time.Date(2026, 11, 23, 2, 25, 0, 0, time.UTC) // the move started at 02:25
	*now = time.Date(2026, 11, 23, 2, 31, 0, 0, time.UTC)
	m.RunDue(context.Background(), *now) // lists alpha alone, and ends
	if m.st.LastNightlyRun != "2026-11-23" {
		t.Fatalf("the night did not end: %+v", m.st)
	}
	b.accounts = append(b.accounts, moved) // the account appears at 02:40
	if !m.WaitsFirstNightly(moved, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)) {
		t.Fatal("a website the night did not list, made before it began, does not wait for the next night")
	}
	*now = time.Date(2026, 11, 24, 2, 31, 0, 0, time.UTC)
	m.RunDue(context.Background(), *now)
	if m.WaitsFirstNightly(moved, time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)) {
		t.Fatal("still waits after the night that backed it up")
	}
	if s := m.Site(moved.ID); s.LastBackup == nil || s.LastBackup.Status != "succeeded" {
		t.Fatalf("the next night did not back it up: %+v", s.LastBackup)
	}
}

func TestNightsAreLateOnTheServersClock(t *testing.T) {
	m, _ := testManager(t, &fakeBroker{})
	m.st.LastNightly = "2026-11-23"
	fresh := site("c", "gamma", true)
	at := time.Date(2026, 11, 25, 1, 0, 0, 0, time.UTC)
	if !m.WaitsFirstNightly(fresh, at) {
		t.Error("at UTC the 24th's night is the one due last; the 23rd's ended")
	}
	m.loc = time.FixedZone("UTC+4", 4*60*60)
	if m.WaitsFirstNightly(fresh, at) {
		t.Error("at UTC+4 the 25th's night is due, and neither it nor the 24th's has ended")
	}
}

// A night that finds no backup storage set up ends without backing up
// anything, so it says nothing of when a website is backed up: until
// backup storage is set up, no website waits for its first nightly backup
// (the panel says backup storage is not set up, and a customer's Home that
// the website has no backup). Setting it up, or a night that finds it set
// up, ends that.
func TestNoWebsiteWaitsWhileThereIsNoBackupStorage(t *testing.T) {
	b := &fakeBroker{accounts: []hostaccounts.Account{site("a", "alpha", true)}, drill: hostaccounts.DrillResult{Passed: true}}
	m, now := testManager(t, b)
	a := site("a", "alpha", true)
	*now = time.Date(2026, 11, 23, 2, 31, 0, 0, time.UTC)
	m.RunDue(context.Background(), *now)
	if len(b.calls) != 0 || m.st.LastNightly != "2026-11-23" {
		t.Fatalf("a night without storage: %q %+v", b.calls, m.st)
	}
	if m.WaitsFirstNightly(a, now.Add(time.Hour)) {
		t.Error("waits for a nightly backup with no backup storage to back it up to")
	}
	// The state file keeps it.
	again, err := Open(m.path, b, fakeRegistry{})
	if err != nil {
		t.Fatal(err)
	}
	again.loc, again.now = m.loc, m.now
	if again.WaitsFirstNightly(a, now.Add(time.Hour)) {
		t.Error("after a restart: waits with no backup storage")
	}
	// Backup storage is set up: tonight's nightly backup takes it.
	if _, err := again.SetTarget(context.Background(), hostaccounts.BackupTargetInput{}, "admin"); err != nil {
		t.Fatal(err)
	}
	b.configured = true
	if !again.WaitsFirstNightly(a, now.Add(time.Hour)) {
		t.Error("backup storage set up: does not wait for tonight's nightly backup")
	}
	// Set up some other way (the broker says so at night): the same.
	b.configured = false
	*now = time.Date(2026, 11, 24, 2, 31, 0, 0, time.UTC)
	again.RunDue(context.Background(), *now)
	fresh := site("c", "gamma", true)
	if again.WaitsFirstNightly(fresh, now.Add(time.Hour)) {
		t.Error("another night without storage: waits")
	}
	b.configured = true
	*now = time.Date(2026, 11, 25, 2, 31, 0, 0, time.UTC)
	again.RunDue(context.Background(), *now)
	if again.st.LastNightlyRun != "2026-11-25" || !again.WaitsFirstNightly(fresh, now.Add(time.Hour)) {
		t.Errorf("after a night that found backup storage set up: waits %v (%+v)", again.WaitsFirstNightly(fresh, now.Add(time.Hour)), again.st)
	}
}
