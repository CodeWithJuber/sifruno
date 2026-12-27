package wizard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
)

// appAccounts is a broker that can install apps too.
type appAccounts struct {
	*fakeAccounts
	appInput hostaccounts.AppInput
	settings []hostaccounts.PHPSettingInput
	cron     []hostaccounts.CronJob
	appErr   error
}

func (f *appAccounts) bump(id string, revision uint64) (hostaccounts.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.accounts {
		if f.accounts[i].ID == id && f.accounts[i].Revision == revision {
			f.accounts[i].Revision++
			return f.accounts[i], nil
		}
	}
	return hostaccounts.Account{}, hostaccounts.ErrConflict
}

func (f *appAccounts) SetPHPSettings(_ context.Context, id string, in hostaccounts.PHPSettingsInput, _ string) (hostaccounts.Account, error) {
	f.record(fmt.Sprintf("php-settings rev=%d", in.ExpectedRevision))
	f.settings = in.Settings
	return f.bump(id, in.ExpectedRevision)
}

func (f *appAccounts) InstallApp(_ context.Context, _ string, in hostaccounts.AppInput, _ string) (hostaccounts.AppResult, error) {
	f.record(fmt.Sprintf("app %s rev=%d", in.App, in.ExpectedRevision))
	f.appInput = in
	return hostaccounts.AppResult{Version: "1"}, f.appErr
}

func (f *appAccounts) SetCron(_ context.Context, id string, in hostaccounts.CronInput, _ string) (hostaccounts.CronResult, error) {
	f.record(fmt.Sprintf("cron rev=%d", in.ExpectedRevision))
	f.cron = in.Jobs
	a, err := f.bump(id, in.ExpectedRevision)
	return hostaccounts.CronResult{Account: a}, err
}

func appFixture(t *testing.T) (fixture, *appAccounts) {
	f := newFixture(t)
	acc := &appAccounts{fakeAccounts: f.acc}
	f.runner.accounts = acc
	return f, acc
}

func appInput(app, domain string) Input {
	in := input(domain)
	in.Kind, in.App = KindApp, app
	if app == hostaccounts.AppNextcloud {
		in.Title = ""
	}
	return in
}

func TestAppJobSucceedsAndOldReleasesCanReadIt(t *testing.T) {
	f, acc := appFixture(t)
	done := f.runJob(t, appInput(hostaccounts.AppNextcloud, "example.com"))
	if done.State != StateSucceeded || done.Kind != KindApp || done.App == nil || done.App.ID != "nextcloud" || done.Error != nil {
		t.Fatalf("finished job: %+v %+v", done, done.Error)
	}
	if got := stepStates(done); got != "account=done web=done ssl=skipped database=done app=done" {
		t.Fatal(got)
	}
	if done.Steps[4].Title != "Install Nextcloud" {
		t.Fatalf("title %q", done.Steps[4].Title)
	}
	if done.Result.URL != "http://example.com/" || done.Result.AdminURL != "http://example.com/index.php/settings/admin" || done.Result.WordPressVersion != "" || done.Result.Database != "example_wp" {
		t.Fatalf("result %+v", done.Result)
	}
	want := "list,create example,web 0001 php=8.3 quota=2048 rev=1 reason=App website wizard,php-settings rev=2,app nextcloud rev=3,list,cron rev=3"
	if got := strings.Join(acc.calls, ","); got != want {
		t.Fatalf("broker calls %s", got)
	}
	if acc.appInput.AdminPassword != testAdminPassword || acc.appInput.DBPassword == "" || acc.appInput.DBName != "example_wp" {
		t.Fatalf("app input %+v", acc.appInput)
	}
	if len(acc.cron) != 1 || !strings.HasSuffix(acc.cron[0].Command, "/home/example/public_html/cron.php") || len(acc.settings) == 0 {
		t.Fatalf("cron %+v settings %+v", acc.cron, acc.settings)
	}

	// The job file is what 0.6.0 reads: a PHP website, with nothing it does
	// not know and no admin address.
	raw, err := os.ReadFile(filepath.Join(f.dir, storeFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`"app":`, `"kind":"app"`, "settings/admin", testAdminPassword, acc.appInput.DBPassword} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("%s holds %q", storeFile, bad)
		}
	}
	if !strings.Contains(string(raw), `"kind":"php"`) {
		t.Errorf("the app job is not stored as a PHP website: %s", raw)
	}
	store, err := OpenStore(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	again, ok := store.Get(done.ID)
	if !ok || again.Kind != KindApp || again.App == nil || again.App.Version != done.App.Version || again.Result.AdminURL != done.Result.AdminURL {
		t.Fatalf("reopened job: %+v %+v", again, again.Result)
	}
}

func TestAppJobFailureUndoes(t *testing.T) {
	f, acc := appFixture(t)
	acc.appErr = &hostaccounts.InstallError{Step: "checksum", Detail: "archive: FAILED"}
	done := f.runJob(t, appInput(hostaccounts.AppJoomla, "example.com"))
	if done.State != StateFailed || done.Error == nil || done.Error.Step != StepApp || !strings.Contains(done.Error.Why, "checksum") {
		t.Fatalf("job %+v %+v", done, done.Error)
	}
	if got := stepStates(done); got != "account=undone web=undone ssl=skipped database=undone app=failed" {
		t.Fatal(got)
	}
	if len(acc.accounts) != 0 || len(f.dbs.server) != 0 || len(acc.cron) != 0 {
		t.Fatalf("left behind: %v %v", acc.accounts, f.dbs.server)
	}
}

func TestAppInputRules(t *testing.T) {
	small := &Plan{Name: "Small", DiskMiB: 1024, Limits: hostaccounts.AccountLimits{MemoryMiB: 1024, CPUPercent: 100}}
	little := &Plan{Name: "Little", DiskMiB: 4096, Limits: hostaccounts.AccountLimits{MemoryMiB: 256, CPUPercent: 100}}
	slow := &Plan{Name: "Slow", DiskMiB: 4096, Limits: hostaccounts.AccountLimits{MemoryMiB: 1024, CPUPercent: 10}}
	slowDisk := &Plan{Name: "Slow disk", DiskMiB: 4096, Limits: hostaccounts.AccountLimits{MemoryMiB: 1024, CPUPercent: 100, IOMiBPerSecond: 1}}
	enough := &Plan{Name: "Enough", DiskMiB: 4096, Limits: hostaccounts.AccountLimits{MemoryMiB: 512, CPUPercent: 25}}
	for name, c := range map[string]struct {
		field  string
		change func(*Input)
	}{
		"not listed":        {"app", func(in *Input) { in.App = "drupal" }},
		"old PHP":           {"php_version", func(in *Input) { in.PHPVersion = "8.1" }},
		"too little disk":   {"quota_mib", func(in *Input) { in.QuotaMiB = 1024 }},
		"plan's disk":       {"plan", func(in *Input) { in.Plan, in.QuotaMiB = small, 1024 }},
		"plan's memory":     {"plan", func(in *Input) { in.Plan, in.QuotaMiB = little, 4096 }},
		"plan's CPU":        {"plan", func(in *Input) { in.Plan, in.QuotaMiB = slow, 4096 }},
		"plan's disk speed": {"plan", func(in *Input) { in.Plan, in.QuotaMiB = slowDisk, 4096 }},
		"a folder as admin": {"admin_user", func(in *Input) { in.AdminUser = ".." }},
		"Joomla's admin":    {"admin_user", func(in *Input) { in.App, in.Title, in.AdminUser = hostaccounts.AppJoomla, "Mine", "a" }},
		"a name":            {"title", func(in *Input) { in.Title = "Mine" }},
		"short password":    {"admin_password", func(in *Input) { in.AdminPassword = "short" }},
		"app on WordPress":  {"app", func(in *Input) { in.Kind, in.Title = KindWordPress, "Mine" }},
	} {
		in := appInput(hostaccounts.AppNextcloud, "example.com")
		c.change(&in)
		_, err := Validate(in)
		refusal, ok := err.(*Refusal)
		if !ok || refusal.Field != c.field {
			t.Errorf("%s: %v", name, err)
		}
	}
	if in, err := Validate(appInput(hostaccounts.AppJoomla, "example.com")); err != nil || in.QuotaMiB != 1024 {
		t.Fatal(in.QuotaMiB, err)
	}
	in := appInput(hostaccounts.AppNextcloud, "example.com")
	in.Plan, in.QuotaMiB = enough, 4096
	if _, err := Validate(in); err != nil {
		t.Fatalf("a plan that gives just enough: %v", err)
	}
	// A broker that cannot install apps starts nothing.
	f := newFixture(t)
	if _, err := f.runner.Start(context.Background(), appInput(hostaccounts.AppJoomla, "example.com"), "admin"); err == nil || len(f.acc.calls) != 1 {
		t.Fatal(err, f.acc.calls)
	}
}
