package wizard

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
)

// The fake broker's PHP versions: phpInstalled is what PHPStatus lists
// (nil: every version, so other tests never install), phpFail fails an
// install with that dnf output, phpVanish drops a version right after it
// is installed, as if someone removed it before the web step.
func (f *fakeMigrationBroker) PHPStatus(context.Context) (hostaccounts.PHPStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	installed := f.phpInstalled
	if installed == nil {
		installed = olsweb.PHPVersions
	}
	return hostaccounts.PHPStatus{Installed: slices.Clone(installed), Installable: slices.Clone(olsweb.PHPVersions), Recent: []hostaccounts.PHPEvent{}}, nil
}

func (f *fakeMigrationBroker) InstallPHP(_ context.Context, in hostaccounts.PHPInstallInput, actor string) (hostaccounts.PHPInstallResult, error) {
	f.order.add("install-php " + in.Version)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.phpReasons = append(f.phpReasons, in.Reason+" | "+actor)
	if f.phpFail != "" {
		return hostaccounts.PHPInstallResult{}, &hostaccounts.PHPInstallError{Detail: f.phpFail}
	}
	if !f.phpVanish {
		f.phpInstalled = append(f.phpInstalled, in.Version)
	}
	return hostaccounts.PHPInstallResult{Version: in.Version, Installed: slices.Clone(f.phpInstalled)}, nil
}

func (f *migrationFixture) migrateWith(t *testing.T, php string) Job {
	t.Helper()
	job, err := f.runner.StartMigration(context.Background(), MigrationInput{Source: sourceID, Username: "shopone", PHP: php}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	done, ok := f.runner.Get(job.ID)
	if !ok {
		t.Fatal("job lost")
	}
	return done
}

func stepOf(job Job, name string) Step {
	for _, s := range job.Steps {
		if s.Name == name {
			return s
		}
	}
	return Step{}
}

func TestNearestPHPPrefersTheNextNewerInstalledVersion(t *testing.T) {
	for _, c := range []struct {
		want      string
		installed []string
		use       string
	}{
		{"7.4", []string{"8.3"}, "8.3"},
		{"8.0", []string{"7.4", "8.1", "8.3"}, "8.1"},
		{"8.1", []string{"7.4", "8.0"}, "8.0"},
		{"8.4", []string{"7.4", "8.3"}, "8.3"},
		{"8.2", []string{"8.3", "8.4", "7.4"}, "8.3"},
		{"8.3", []string{"8.3"}, "8.3"},
		{"7.4", nil, ""},
	} {
		if got := NearestPHP(c.want, c.installed); got != c.use {
			t.Errorf("%s of %v: %q, want %q", c.want, c.installed, got, c.use)
		}
	}
}

func TestMigrationInstallsTheSitesPHPBeforeAnythingIsMade(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.PHPSource = "ea-php74"
	f.broker.phpInstalled = []string{"8.3"}
	job := f.migrate(t)
	if job.State != StateSucceeded || job.Migration.PHPChoice != PHPInstall {
		t.Fatalf("job: %+v %+v", job, job.Error)
	}
	all := f.order.all
	install, create := slices.Index(all, "install-php 7.4"), slices.IndexFunc(all, func(s string) bool { return strings.HasPrefix(s, "create ") })
	if install < 0 || create < install || !slices.ContainsFunc(all, func(s string) bool { return strings.HasPrefix(s, "web ") && strings.Contains(s, "php=7.4") }) {
		t.Fatalf("order: %q", all)
	}
	if s := stepOf(job, StepPHP); s.State != StepDone || !strings.Contains(s.Message, "Installed PHP 7.4") {
		t.Fatalf("php step: %+v", s)
	}
	if len(f.broker.phpReasons) != 1 || !strings.Contains(f.broker.phpReasons[0], "shop.example.test") || !strings.HasSuffix(f.broker.phpReasons[0], "| test operator") {
		t.Fatalf("reasons: %q", f.broker.phpReasons)
	}
	for _, n := range job.Migration.Notes {
		if strings.Contains(n, "PHP") {
			t.Fatalf("a PHP note for an exact version: %q", n)
		}
	}
	// Installed already: nothing to install, and the step says so.
	f2 := newMigrationFixture(t)
	f2.broker.phpInstalled = []string{"8.1", "8.3"}
	job = f2.migrate(t)
	if s := stepOf(job, StepPHP); job.State != StateSucceeded || s.State != StepDone || !strings.Contains(s.Message, "already installed") || slices.ContainsFunc(f2.order.all, func(s string) bool { return strings.HasPrefix(s, "install-php") }) {
		t.Fatalf("installed already: %+v %q", s, f2.order.all)
	}
}

func TestMigrationRunsTheNearestInstalledPHPWhenAskedAndWarns(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.PHPSource = "ea-php80"
	f.broker.phpInstalled = []string{"8.1", "8.3"}
	job := f.migrateWith(t, PHPNearest)
	if job.State != StateSucceeded || job.Migration.PHPChoice != PHPNearest {
		t.Fatalf("job: %+v %+v", job, job.Error)
	}
	if slices.ContainsFunc(f.order.all, func(s string) bool { return strings.HasPrefix(s, "install-php") }) ||
		!slices.ContainsFunc(f.order.all, func(s string) bool { return strings.HasPrefix(s, "web ") && strings.Contains(s, "php=8.1") }) {
		t.Fatalf("order: %q", f.order.all)
	}
	m := job.Migration
	if m.Gate != GateClosed || !slices.ContainsFunc(m.Notes, func(n string) bool {
		return strings.Contains(n, "PHP 8.0") && strings.Contains(n, "PHP 8.1") && strings.Contains(n, "may not work")
	}) {
		t.Fatalf("the warning: %+v %q", m.Gate, m.Notes)
	}
	if s := stepOf(job, StepPHP); s.State != StepSkipped || !strings.Contains(s.Message, "8.1") {
		t.Fatalf("php step: %+v", s)
	}
	// The source step names the old site's version beside its package, and
	// the copy's apart: never "PHP 8.1 (ea-php80)", which reads as if the
	// old site ran 8.1.
	if s := stepOf(job, StepSource); !strings.Contains(s.Message, ", PHP 8.0 (ea-php80) on the old site and PHP 8.1 on the copy, ") || strings.Contains(s.Message, "8.1 (ea-php80)") {
		t.Fatalf("source step: %q", s.Message)
	}
}

// The source step says which PHP the old site runs and which the copy runs:
// one version when they are the same, both when the copy runs another.
func TestTheSourceStepNamesBothPHPVersions(t *testing.T) {
	for _, c := range []struct {
		source, want string
		exact        bool
		use, says    string
	}{
		{"ea-php81", "8.1", true, "8.1", "PHP 8.1 (ea-php81)"},
		{"ea-php80", "8.0", true, "8.1", "PHP 8.0 (ea-php80) on the old site and PHP 8.1 on the copy"},
		{"php8.2-fpm", "8.2", true, "8.3", "PHP 8.2 (php8.2-fpm) on the old site and PHP 8.3 on the copy"},
		{"ea-php56", "7.4", false, "7.4", "ea-php56 on the old site and PHP 7.4 on the copy"},
		{"ea-php56", "7.4", false, "8.3", "ea-php56 on the old site and PHP 8.3 on the copy"},
		{"", "8.3", false, "8.3", "an unnamed PHP version on the old site and PHP 8.3 on the copy"},
	} {
		if got := phpOfMove(c.source, c.want, c.exact, c.use); got != c.says {
			t.Errorf("%q %s %v %s: %q, want %q", c.source, c.want, c.exact, c.use, got, c.says)
		}
	}
	// The same on a move from another Linux server.
	f := newMigrationFixture(t)
	f.broker.via, f.broker.plan, f.broker.phpInstalled = hostaccounts.ViaServer, serverPlan(), []string{"8.3"}
	started, err := f.runner.StartMigration(context.Background(), MigrationInput{Source: sourceID, Username: "blog", Site: "blog.example.test", PHP: PHPNearest}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	job, _ := f.runner.Get(started.ID)
	if s := stepOf(job, StepSource); !strings.Contains(s.Message, ", PHP 8.2 (php8.2-fpm) on the old site and PHP 8.3 on the copy, ") {
		t.Fatalf("source step: %q %+v", s.Message, job.Error)
	}
}

func TestMigrationWithNoPHPInstalledAtAllStopsBeforeAnything(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.PHPSource = "ea-php74"
	f.broker.phpInstalled = []string{}
	job := f.migrateWith(t, PHPNearest)
	if job.State != StateFailed || job.Error.Step != StepSource || !strings.Contains(job.Error.Why, "No PHP version is installed") || slices.ContainsFunc(f.order.all, func(s string) bool { return strings.HasPrefix(s, "create ") }) {
		t.Fatalf("job: %+v %q", job.Error, f.order.all)
	}
}

func TestAFailedPHPInstallMakesNothingAndSaysWhy(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.PHPSource = "ea-php74"
	f.broker.phpInstalled = []string{"8.3"}
	f.broker.phpFail = "Error: Failed to download metadata for repo 'litespeed'"
	job := f.migrate(t)
	e := job.Error
	if job.State != StateFailed || e.Step != StepPHP || !strings.Contains(e.What, "PHP") || !strings.Contains(e.Why, "PHP 7.4 could not be installed") || !strings.Contains(e.Why, "Nothing was made") ||
		!strings.Contains(e.Next, "nearest installed") || !strings.Contains(e.Technical, "Failed to download metadata") {
		t.Fatalf("error: %+v", e)
	}
	if slices.ContainsFunc(f.order.all, func(s string) bool { return strings.HasPrefix(s, "create ") || strings.HasPrefix(s, "web ") }) {
		t.Fatalf("something was made: %q", f.order.all)
	}
}

func TestTheWebStepChecksThePHPVersionAgain(t *testing.T) {
	f := newMigrationFixture(t)
	f.broker.plan.PHPSource = "ea-php74"
	f.broker.phpInstalled = []string{"8.3"}
	f.broker.phpVanish = true
	job := f.migrate(t)
	e := job.Error
	if job.State != StateFailed || e.Step != StepWeb || !strings.Contains(e.Why, "PHP 7.4 is not installed") || slices.ContainsFunc(f.order.all, func(s string) bool { return strings.HasPrefix(s, "web ") }) {
		t.Fatalf("job: %+v %q", e, f.order.all)
	}
	if s := stepOf(job, StepAccount); s.State != StepUndone {
		t.Fatalf("the account stayed: %+v", s)
	}
	// The broker's own refusal, should the version go between the check
	// and the change, reads the same way.
	f2 := newMigrationFixture(t)
	f2.acc.webErr = hostaccounts.ErrPHPMissing
	job = f2.migrate(t)
	if job.State != StateFailed || job.Error.Step != StepWeb || !strings.Contains(job.Error.Why, "not installed on this server") {
		t.Fatalf("job: %+v", job.Error)
	}
}

func TestStartMigrationTakesOnlyTheTwoPHPChoices(t *testing.T) {
	f := newMigrationFixture(t)
	for _, php := range []string{"keep", "8.1", "Install", " nearest"} {
		_, err := f.runner.StartMigration(context.Background(), MigrationInput{Source: sourceID, Username: "shopone", PHP: php}, "test operator")
		var refusal *Refusal
		if !errors.Is(err, ErrInvalid) || !errors.As(err, &refusal) || !strings.Contains(refusal.Detail, "php must be install or nearest") {
			t.Fatalf("%q: %v", php, err)
		}
	}
}
