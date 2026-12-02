package wizard

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

// phpBroker is the broker's PHP versions surface as a new website's job
// sees it. Its MigrationBroker is nil, so any other migration operation the
// job asked for would panic: a new website uses only PHPStatus and
// InstallPHP. installed is what the server has; installing, while above 0,
// is how many more status reads still find another install running for
// busy; statusErr fails every status read; installErr fails an install.
type phpBroker struct {
	MigrationBroker

	mu         sync.Mutex
	order      *journal
	installed  []string
	busy       string
	installing int
	statusErr  error
	installErr error
	reasons    []string
	during     func() // runs inside InstallPHP, while the install "runs"
}

func (b *phpBroker) PHPStatus(context.Context) (hostaccounts.PHPStatus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.order.add("php-status")
	if b.statusErr != nil {
		return hostaccounts.PHPStatus{}, b.statusErr
	}
	status := hostaccounts.PHPStatus{Installed: slices.Clone(b.installed), Installable: []string{"7.4", "8.0", "8.1", "8.2", "8.3", "8.4"}, Recent: []hostaccounts.PHPEvent{}}
	if b.installing > 0 {
		b.installing--
		status.Installing = b.busy
		if b.installing == 0 {
			b.installed = append(b.installed, b.busy)
		}
	}
	return status, nil
}

func (b *phpBroker) InstallPHP(_ context.Context, in hostaccounts.PHPInstallInput, actor string) (hostaccounts.PHPInstallResult, error) {
	b.order.add("install-php " + in.Version)
	if b.during != nil {
		b.during()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reasons = append(b.reasons, in.Reason+" | "+actor)
	if b.installErr != nil {
		return hostaccounts.PHPInstallResult{}, b.installErr
	}
	b.installed = append(b.installed, in.Version)
	return hostaccounts.PHPInstallResult{Version: in.Version, Installed: slices.Clone(b.installed)}, nil
}

// newPHPFixture is a runner whose broker has only the versions installed.
func newPHPFixture(t *testing.T, installed ...string) (fixture, *phpBroker) {
	t.Helper()
	f := newFixture(t)
	b := &phpBroker{order: f.order, installed: installed}
	f.runner.EnableMigrations(MigrationOptions{Broker: b})
	f.runner.phpPoll = time.Millisecond
	return f, b
}

func withPHP(in Input, version string) Input {
	in.PHPVersion = version
	return in
}

func calls(order *journal, prefix string) []string {
	order.mu.Lock()
	defer order.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(order.all), func(s string) bool { return !strings.HasPrefix(s, prefix) })
}

// On a fresh server only PHP 8.3 is installed. A website asked for with
// another version gets that version installed first, through the broker's
// typed install, then goes live with it: for WordPress and for a PHP site.
func TestNewWebsiteInstallsAMissingPHPVersionFirst(t *testing.T) {
	for _, c := range []struct {
		name string
		in   Input
		web  string
	}{
		{"wordpress", withPHP(input("example.com"), "8.4"), "web 0001 php=8.4 quota=1024 rev=1 reason=WordPress wizard"},
		{"php site", Input{Kind: KindPHP, Domain: "example.com", PHPVersion: "8.1"}, "web 0001 php=8.1 quota=1024 rev=1 reason=PHP site wizard"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, b := newPHPFixture(t, "8.3")
			var during Step
			b.during = func() {
				for _, j := range f.runner.List() {
					during = j.Steps[1]
				}
			}
			done := f.runJob(t, c.in)
			if done.State != StateSucceeded || done.Error != nil {
				t.Fatalf("job: %s %+v", stepStates(done), done.Error)
			}
			all := f.order.all
			install, web := slices.Index(all, "install-php "+c.in.PHPVersion), slices.Index(all, c.web)
			if install < 0 || web < install || slices.IndexFunc(all, func(s string) bool { return strings.HasPrefix(s, "create ") }) > install {
				t.Fatalf("order: %q", all)
			}
			if during.State != StepRunning || during.Message != "Installing PHP "+c.in.PHPVersion+" on this server first. This takes a few minutes." {
				t.Fatalf("web step while installing: %+v", during)
			}
			if s := done.Steps[1]; s.State != StepDone || s.Message != "Installed PHP "+c.in.PHPVersion+" on this server, then put the site live with it." {
				t.Fatalf("web step: %+v", s)
			}
			if !slices.Equal(b.reasons, []string{"New website example.com asked for PHP " + c.in.PHPVersion + " | local-operator"}) {
				t.Fatalf("install reasons %q", b.reasons)
			}
		})
	}
}

// A version the server has is not installed again.
func TestNewWebsiteWithAnInstalledPHPVersionInstallsNothing(t *testing.T) {
	f, b := newPHPFixture(t, "8.3")
	done := f.runJob(t, input("example.com"))
	if done.State != StateSucceeded || len(calls(f.order, "install-php")) != 0 || len(b.reasons) != 0 {
		t.Fatalf("job %s, calls %q", stepStates(done), f.order.all)
	}
	if s := done.Steps[1]; s.Message != "The site is live with PHP 8.3." {
		t.Fatalf("web step: %+v", s)
	}
}

// The broker runs one install at a time. A version being installed is
// waited for; another version being installed is waited for, then this
// one is installed.
func TestNewWebsiteWaitsForAPHPInstallThatIsRunning(t *testing.T) {
	f, b := newPHPFixture(t, "8.3")
	b.busy, b.installing = "8.4", 3
	done := f.runJob(t, Input{Kind: KindPHP, Domain: "example.com", PHPVersion: "8.4"})
	if done.State != StateSucceeded || len(calls(f.order, "install-php")) != 0 || len(calls(f.order, "php-status")) != 4 {
		t.Fatalf("job %s, calls %q", stepStates(done), f.order.all)
	}
	if s := done.Steps[1]; s.Message != "The site is live with PHP 8.4." {
		t.Fatalf("web step: %+v", s)
	}

	f, b = newPHPFixture(t, "8.3")
	b.busy, b.installing = "8.2", 2
	done = f.runJob(t, Input{Kind: KindPHP, Domain: "example.com", PHPVersion: "8.4"})
	if done.State != StateSucceeded || !slices.Equal(calls(f.order, "install-php"), []string{"install-php 8.4"}) {
		t.Fatalf("job %s, calls %q", stepStates(done), f.order.all)
	}
}

// A failed install stops the job before the web change, says what to do,
// and undoes the account; the server keeps its PHP as it was.
func TestNewWebsitePHPInstallFailureSaysWhatToDo(t *testing.T) {
	f, b := newPHPFixture(t, "8.3")
	b.installErr = &hostaccounts.PHPInstallError{Detail: "Error: Unable to find a match: lsphp84-intl"}
	done := f.runJob(t, Input{Kind: KindPHP, Domain: "example.com", PHPVersion: "8.4"})
	e := done.Error
	if done.State != StateFailed || e == nil || e.Step != StepWeb || len(calls(f.order, "web ")) != 0 {
		t.Fatalf("job %s %+v, calls %q", stepStates(done), e, f.order.all)
	}
	if e.Why != "PHP 8.4 could not be installed on this server: its package manager (dnf) failed, so the site was not put live." ||
		e.Next != "Open Technical details for dnf's own words and put the cause right (often the server cannot reach its package repositories). Then press Back to the form and create the website again, or choose a version marked as installed." ||
		e.Technical != "dnf: Error: Unable to find a match: lsphp84-intl" {
		t.Fatalf("error: %+v", e)
	}
	if got := stepStates(done); got != "account=undone web=failed ssl=skipped database=skipped placeholder=skipped" {
		t.Fatal(got)
	}

	f, b = newPHPFixture(t, "8.3")
	b.installErr = hostaccounts.ErrUnavailable
	done = f.runJob(t, Input{Kind: KindPHP, Domain: "example.com", PHPVersion: "8.4"})
	if e := done.Error; done.State != StateFailed || e.Why != "The account service did not install PHP 8.4, so the site was not put live." || e.Next != "Check that the account service (sifruno-broker) is running, then create the website again." {
		t.Fatalf("job %+v", done.Error)
	}
}

// When the broker cannot say which versions it has, the job installs
// nothing and asks for the web change: the broker's own refusal of a
// missing version stays the safety net, and its next step names a page
// that exists on a server with no website yet.
func TestPHPMissingNextNamesAPageThatExists(t *testing.T) {
	const next = "Press Back to the form and create the website again: New website installs a missing PHP version first. Or choose a version marked as installed there."
	f, b := newPHPFixture(t, "8.3")
	b.statusErr = hostaccounts.ErrUnavailable
	f.acc.webErr = hostaccounts.ErrPHPMissing
	done := f.runJob(t, Input{Kind: KindPHP, Domain: "example.com", PHPVersion: "8.4"})
	if e := done.Error; done.State != StateFailed || e.Step != StepWeb || e.Next != next || len(calls(f.order, "install-php")) != 0 {
		t.Fatalf("job %+v, calls %q", done.Error, f.order.all)
	}
	// Without the broker's PHP operations (no migrations), the same.
	g := newFixture(t)
	g.acc.webErr = hostaccounts.ErrPHPMissing
	done = g.runJob(t, input("example.com"))
	if e := done.Error; done.State != StateFailed || e.Why != "The site's PHP version is not installed on this server, so the site was not put live." || e.Next != next || strings.Contains(e.Next, "Settings") {
		t.Fatalf("job %+v", done.Error)
	}
}

// An install takes minutes and gets its own time past the web step's.
// When it fails after the step's own time is up, or the web change after
// it does, the job says why in their words, not that the step was slow.
func TestNewWebsiteSlowPHPInstallKeepsItsOwnReason(t *testing.T) {
	f, b := newPHPFixture(t, "8.3")
	f.runner.limit = 50 * time.Millisecond
	f.runner.waits = map[string]time.Duration{}
	b.during = func() { time.Sleep(120 * time.Millisecond) }
	b.installErr = &hostaccounts.PHPInstallError{Detail: "Error: Unable to find a match: lsphp84-intl"}
	done := f.runJob(t, Input{Kind: KindPHP, Domain: "example.com", PHPVersion: "8.4"})
	if e := done.Error; done.State != StateFailed || e.Step != StepWeb || !strings.HasPrefix(e.Why, "PHP 8.4 could not be installed") || !strings.HasPrefix(e.Next, "Open Technical details for dnf's own words") {
		t.Fatalf("slow failed install: %+v", done.Error)
	}

	f, b = newPHPFixture(t, "8.3")
	f.runner.limit = 50 * time.Millisecond
	f.runner.waits = map[string]time.Duration{StepWeb: time.Second}
	b.during = func() { time.Sleep(120 * time.Millisecond) }
	f.acc.webErr = hostaccounts.ErrWebRejected
	done = f.runJob(t, Input{Kind: KindPHP, Domain: "example.com", PHPVersion: "8.4"})
	if e := done.Error; done.State != StateFailed || e.Step != StepWeb || !strings.HasPrefix(e.Why, "The web server's configuration test failed") {
		t.Fatalf("web change refused after a slow install: %+v", done.Error)
	}
}

// Running out of time while another install holds the broker stops the
// step like any slow step, and nothing is installed.
func TestNewWebsiteStopsWaitingForAPHPInstallAtItsLimit(t *testing.T) {
	f, b := newPHPFixture(t, "8.3")
	b.busy, b.installing = "8.2", 1<<30
	f.runner.limit = 50 * time.Millisecond
	f.runner.waits = map[string]time.Duration{}
	done := f.runJob(t, Input{Kind: KindPHP, Domain: "example.com", PHPVersion: "8.4"})
	if e := done.Error; done.State != StateFailed || e.Step != StepWeb || !strings.Contains(e.Why, "took longer than the panel waits") || len(calls(f.order, "install-php")) != 0 {
		t.Fatalf("job %+v, installs %q", done.Error, calls(f.order, "install-php"))
	}
}
