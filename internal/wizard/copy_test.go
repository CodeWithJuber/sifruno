package wizard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/dbhost"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
)

// copyAccounts is a broker that can copy a WordPress too.
type copyAccounts struct {
	*appAccounts
	check    hostaccounts.WordPressCopyCheck
	checkErr error
	copyErr  error
	copyF    func(context.Context) error
	in       hostaccounts.WordPressCopyInput
	checkFor time.Duration
	copyFor  time.Duration
	moved    []olsweb.PHPSetting
	panel    []olsweb.PHPSetting
	plan     hostaccounts.PlanInput
	away     int // how many List calls the broker does not answer
}

func (f *copyAccounts) List(ctx context.Context) ([]hostaccounts.Account, error) {
	f.mu.Lock()
	if f.away > 0 {
		f.away--
		f.mu.Unlock()
		return nil, hostaccounts.ErrUnavailable
	}
	f.mu.Unlock()
	return f.fakeAccounts.List(ctx)
}

func (f *copyAccounts) Create(ctx context.Context, in hostaccounts.CreateInput, actor string) (hostaccounts.Account, error) {
	a, err := f.fakeAccounts.Create(ctx, in, actor)
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.accounts {
		if f.accounts[i].ID == a.ID {
			f.accounts[i].CreatedAt = time.Now()
		}
	}
	return a, err
}

func (f *copyAccounts) SetPlan(_ context.Context, id string, in hostaccounts.PlanInput, _ string) (hostaccounts.Account, error) {
	f.record(fmt.Sprintf("plan %s rev=%d", in.Plan, in.ExpectedRevision))
	f.plan = in
	return f.bump(id, in.ExpectedRevision)
}

func (f *copyAccounts) PHPSettings(_ context.Context, id string) (hostaccounts.PHPSettingsView, error) {
	if id != originalID {
		return hostaccounts.PHPSettingsView{AccountID: id, MemoryMiB: 1024}, nil
	}
	return hostaccounts.PHPSettingsView{AccountID: id, MemoryMiB: 1024, Moved: f.moved, Panel: f.panel}, nil
}

func (f *copyAccounts) CheckWordPressCopy(ctx context.Context, id string, in hostaccounts.WordPressCopyCheckInput, _ string) (hostaccounts.WordPressCopyCheck, error) {
	f.record(fmt.Sprintf("check %s rev=%d", id[28:], in.ExpectedRevision))
	f.checkFor = timeLeft(ctx)
	return f.check, f.checkErr
}

func (f *copyAccounts) CopyWordPress(ctx context.Context, id string, in hostaccounts.WordPressCopyInput, _ string) (hostaccounts.WordPressCopyResult, error) {
	f.record(fmt.Sprintf("copy %s from %s rev=%d source=%d", id[28:], in.Source[28:], in.ExpectedRevision, in.SourceRevision))
	f.in, f.copyFor = in, timeLeft(ctx)
	if f.copyF != nil {
		if err := f.copyF(ctx); err != nil {
			return hostaccounts.WordPressCopyResult{}, err
		}
	}
	if f.copyErr != nil {
		return hostaccounts.WordPressCopyResult{}, f.copyErr
	}
	a, err := f.bump(id, in.ExpectedRevision)
	return hostaccounts.WordPressCopyResult{Revision: a.Revision, Version: "7.1.5", Rules: true, Replaced: []hostaccounts.WordPressCopyAddress{{Name: "example.com", Count: 41}, {Name: "www.example.com", Count: 0}, {Name: "the home folder", Count: 2}}}, err
}

var originalID = fmt.Sprintf("%032x", 1)

// copyFixture has a live WordPress website, example.com, as its first account.
func copyFixture(t *testing.T) (fixture, *copyAccounts) {
	f := newFixture(t)
	acc := &copyAccounts{appAccounts: &appAccounts{fakeAccounts: f.acc}, check: hostaccounts.WordPressCopyCheck{Version: "7.1.5", FilesBytes: 150 << 20, DatabaseBytes: 3 << 20, NeedBytes: 160 << 20}}
	f.runner.accounts = acc
	f.runner.copyPoll = time.Millisecond
	if made := f.runJob(t, input("example.com")); made.State != StateSucceeded || made.Result.AccountID != originalID {
		t.Fatalf("the source: %+v %+v", made, made.Error)
	}
	acc.accounts[0].Web.PHPVersion, acc.accounts[0].Web.QuotaMiB, acc.accounts[0].Revision = "8.4", 3000, 7
	acc.calls = nil
	return f, acc
}

func copyInput(domain string) Input {
	return Input{Domain: domain, Copy: &Copy{AccountID: originalID, ExpectedRevision: 7}}
}

// onlySource fails when anything but the source is on the server.
func onlySource(t *testing.T, f fixture, acc *copyAccounts) {
	t.Helper()
	if len(acc.accounts) != 1 || acc.accounts[0].ID != originalID || acc.accounts[0].Revision != 7 {
		t.Errorf("accounts: %+v", acc.accounts)
	}
	for key, there := range f.dbs.server {
		if there && !strings.HasSuffix(key, " example_wp") {
			t.Errorf("left on the database server: %s", key)
		}
	}
}

func TestACopyIsAWebsiteThatKnowsItsSource(t *testing.T) {
	f, acc := copyFixture(t)
	limits := hostaccounts.AccountLimits{Processes: 50, MemoryMiB: 2048, CPUPercent: 100}
	acc.accounts[0].Limits = limits
	acc.panel = []olsweb.PHPSetting{{Name: "memory_limit", Value: "512M"}}
	acc.moved = []olsweb.PHPSetting{{Name: "memory_limit", Value: "256M"}, {Name: "max_input_vars", Value: "5000"}, {Name: "upload_max_filesize", Value: "9G"}, {Name: "display_errors", Value: "1", Flag: true}}
	done := f.runJob(t, copyInput("test.example.com"))
	if done.State != StateSucceeded || done.Kind != KindWordPress || done.Error != nil {
		t.Fatalf("job %+v %+v", done, done.Error)
	}
	if got := stepStates(done); got != "account=done web=done ssl=skipped database=done wordpress=done" {
		t.Fatal(got)
	}
	if done.Steps[0].Title != copyStepTitles[StepAccount] || done.Steps[4].Title != "Copy the website" {
		t.Fatalf("titles %q, %q", done.Steps[0].Title, done.Steps[4].Title)
	}
	want := "list,list,check 0001 rev=7,create test,plan default rev=1,web 0002 php=8.4 quota=3000 rev=2 reason=Test copy of example.com,php-settings rev=3,list,copy 0002 from 0001 rev=4 source=7"
	if got := strings.Join(acc.calls, ","); got != want {
		t.Fatalf("broker calls\n%s\nwant\n%s", got, want)
	}
	if acc.plan.Limits != limits {
		t.Errorf("limits %+v", acc.plan.Limits)
	}
	if got := fmt.Sprint(acc.settings); got != "[{memory_limit 512M} {max_input_vars 5000}]" {
		t.Errorf("PHP settings %s", got)
	}
	if acc.in.DBName != "test_wp" || acc.in.DBUser != "test_wp" || acc.in.DBPassword != f.dbs.password || acc.in.DBPassword == "" || acc.in.HTTPS {
		t.Errorf("copy input %+v", acc.in)
	}
	if acc.checkFor < 12*time.Minute || acc.copyFor < hostaccounts.WordPressCopyTimeout {
		t.Errorf("time given: %s for the check, %s for the copy", acc.checkFor, acc.copyFor)
	}
	message := done.Steps[4].Message
	for _, part := range []string{"example.com (41), the home folder (2).", "public_html/.htaccess"} {
		if !strings.Contains(message, part) {
			t.Errorf("the last step says %q, without %q", message, part)
		}
	}
	if strings.Contains(message, "www.example.com") {
		t.Errorf("an address that was nowhere is listed: %q", message)
	}
	if done.CopyOf == nil || done.CopyOf.AccountID != originalID || done.CopyOf.Domain != "example.com" || done.Result.WordPressVersion != "7.1.5" || done.Result.URL != "http://test.example.com/" {
		t.Fatalf("copy of %+v, result %+v", done.CopyOf, done.Result)
	}

	// The job file is what the release before reads, and no file holds the
	// password.
	raw, err := os.ReadFile(filepath.Join(f.dir, storeFile))
	if err != nil {
		t.Fatal(err)
	}
	aside, err := os.ReadFile(filepath.Join(f.dir, copyFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "copy_of") || strings.Contains(string(raw)+string(aside), acc.in.DBPassword) {
		t.Errorf("stored: %s\n%s", raw, aside)
	}
	store, err := OpenStore(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if again, ok := store.Get(done.ID); !ok || again.CopyOf == nil || again.CopyOf.AccountID != originalID || again.unfinishedCopy() {
		t.Fatalf("reopened: %+v", again.CopyOf)
	}
}

func TestACopyIsRefusedBeforeItStarts(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*copyAccounts, *Input)
		reason error
		says   string
	}{
		"changed":       {func(a *copyAccounts, _ *Input) { a.accounts[0].Revision = 8 }, ErrConflict, "Reload the page"},
		"suspended":     {func(a *copyAccounts, _ *Input) { a.accounts[0].State = "suspended" }, ErrConflict, "Resume it first"},
		"gone":          {func(_ *copyAccounts, in *Input) { in.Copy.AccountID = fmt.Sprintf("%032x", 9) }, ErrConflict, "no longer on this server"},
		"its own name":  {func(_ *copyAccounts, in *Input) { in.Domain = "example.com" }, ErrConflict, "example.com"},
		"its www name":  {func(_ *copyAccounts, in *Input) { in.Domain = "www.example.com" }, ErrConflict, "test.example.com"},
		"an alias":      {func(a *copyAccounts, in *Input) { in.Domain = "www.shop.example" }, ErrConflict, "test.shop.example"},
		"no domain":     {func(_ *copyAccounts, in *Input) { in.Domain = "nonsense" }, ErrInvalid, "domain name"},
		"its own title": {func(_ *copyAccounts, in *Input) { in.Title = "Mine" }, ErrInvalid, "everything but its domain"},
		"PHP unknown":   {func(a *copyAccounts, _ *Input) { a.accounts[0].Web.PHPVersion = "" }, ErrConflict, "PHP version"},
	} {
		f, acc := copyFixture(t)
		acc.accounts[0].SiteDomains = &hostaccounts.SiteDomainsSummary{Aliases: []string{"shop.example"}}
		in := copyInput("test.example.com")
		tc.change(acc, &in)
		_, err := f.runner.Start(context.Background(), in, "local-operator")
		var refused *Refusal
		if !errors.As(err, &refused) || !errors.Is(refused.Reason, tc.reason) || !strings.Contains(refused.Detail, tc.says) {
			t.Errorf("%s: %v", name, err)
		}
		f.runner.Wait()
		for _, call := range acc.calls {
			if call != "list" {
				t.Errorf("%s: %q was called", name, call)
			}
		}
	}
	// A broker of the release before has no such operation.
	f := newFixture(t)
	f.runJob(t, input("example.com"))
	if _, err := f.runner.Start(context.Background(), copyInput("test.example.com"), "local-operator"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("an older Panel helper: %v", err)
	}
}

// A website that cannot be copied leaves nothing behind: the check comes before
// the account.
func TestAWebsiteThatCannotBeCopiedLeavesNothing(t *testing.T) {
	for reason, says := range map[string]string{
		hostaccounts.CopyMultisite:   "multisite",
		hostaccounts.CopyStart:       "stopped with an error",
		hostaccounts.CopyServerSpace: "A copy needs 2.5 GB free on the server while it is made, and 800 MB can be used.",
		hostaccounts.CopyPlanSpace:   "take 2.5 GB, and the copy's disk limit is 800 MB",
	} {
		f, acc := copyFixture(t)
		acc.checkErr = &hostaccounts.WordPressCopyError{Reason: reason, Detail: "PHP Fatal error: x", Need: 2560 << 20, Free: 800 << 20}
		done := f.runJob(t, copyInput("test.example.com"))
		if done.State != StateFailed || done.Error.Step != StepAccount || done.Error.What != "No test copy was made." || !strings.Contains(done.Error.Why, says) || done.Error.Next == "" {
			t.Errorf("%s: %+v", reason, done.Error)
		}
		if slices.ContainsFunc(acc.calls, func(c string) bool { return strings.HasPrefix(c, "create") }) {
			t.Errorf("%s: an account was made: %v", reason, acc.calls)
		}
		onlySource(t, f, acc)
	}

	// The plan's own disk limit counts, not the source's.
	f, acc := copyFixture(t)
	acc.check.FilesBytes = 2 << 30
	in := copyInput("test.example.com")
	in.Plan, in.QuotaMiB = &Plan{Name: "Small", DiskMiB: 1024}, 1024
	if done := f.runJob(t, in); done.State != StateFailed || !strings.Contains(done.Error.Why, "take 2 GB, and the copy's disk limit is 1 GB") {
		t.Errorf("too large for its plan: %+v", done.Error)
	}
	onlySource(t, f, acc)
}

func TestHalfACopyIsTakenAway(t *testing.T) {
	f, acc := copyFixture(t)
	acc.copyErr = &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyFiles, Detail: "tar: disk quota exceeded"}
	done := f.runJob(t, copyInput("test.example.com"))
	if got := stepStates(done); done.State != StateFailed || got != "account=undone web=undone ssl=skipped database=undone wordpress=failed" {
		t.Fatalf("%s %s", done.State, got)
	}
	if !strings.HasPrefix(done.Error.Technical, "files: tar: disk quota exceeded") || strings.Contains(done.Error.Next, "Still on the server") || done.unfinishedCopy() {
		t.Fatalf("%+v %+v", done.Error, done.CopyOf)
	}
	onlySource(t, f, acc)
}

// The Panel helper stops in the middle of the copy: the job waits for it and
// takes away what it made, also while the helper still ends what was running.
func TestACopyWaitsForThePanelHelperToTakeItAway(t *testing.T) {
	f, acc := copyFixture(t)
	acc.copyF = func(context.Context) error {
		acc.mu.Lock()
		defer acc.mu.Unlock()
		acc.away, acc.busyDeletes = 5, 3
		return hostaccounts.ErrUnavailable
	}
	done := f.runJob(t, copyInput("test.example.com"))
	if done.State != StateFailed || done.unfinishedCopy() || !strings.Contains(done.Error.Why, "Panel helper") || !strings.HasSuffix(done.Error.Next, "then make the test copy again.") {
		t.Fatalf("%+v %+v", done.Error, done.CopyOf)
	}
	onlySource(t, f, acc)
}

// What is still there when the job ends is tried again, until it is gone.
func TestWhatACopyLeftIsTriedAgain(t *testing.T) {
	f, acc := copyFixture(t)
	f.runner.copyClear = 20 * time.Millisecond
	acc.copyF = func(context.Context) error {
		acc.mu.Lock()
		defer acc.mu.Unlock()
		acc.delErr = hostaccounts.ErrConflict
		return hostaccounts.ErrUnavailable
	}
	done := f.runJob(t, copyInput("test.example.com"))
	if done.State != StateFailed || !done.unfinishedCopy() || !strings.Contains(done.Error.Next, "Still on the server: the hosting account test. The panel goes on trying") {
		t.Fatalf("%+v %+v", done.Error, done.CopyOf)
	}
	acc.mu.Lock()
	acc.delErr = nil
	acc.mu.Unlock()
	waitFor(t, func() bool { j, _ := f.runner.Get(done.ID); return !j.unfinishedCopy() })
	j, _ := f.runner.Get(done.ID)
	if !strings.HasPrefix(j.Error.Next, copyRemoved) || strings.Contains(j.Error.Next, "Still") {
		t.Errorf("after it: %q", j.Error.Next)
	}
	onlySource(t, f, acc)
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !done(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it did not happen in 10 seconds")
		}
	}
}

// cutShort is a copy the panel stopped in the middle of: the store as the next
// panel opens it, and that panel.
func cutShort(t *testing.T, f fixture, acc *copyAccounts, change func(*Job)) (*Runner, Job) {
	t.Helper()
	j := newJob(strings.Repeat("a", 32), "test.example.com", "local-operator", time.Now())
	j.CopyOf = &CopyOf{AccountID: originalID, Domain: "example.com", made: &copyMade{Username: "test", Asked: timestamp(time.Now())}}
	j.Steps[0].State = StepRunning
	change(&j)
	if err := f.runner.store.put(j); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	r := New(acc, f.dbs, store, nil)
	r.copyPoll, r.copyClear = time.Millisecond, 5*time.Second
	seen, _ := r.Get(j.ID)
	if seen.State != StateFailed || seen.Error.What != copyRestartWhat {
		t.Fatalf("after the restart: %s %+v", seen.State, seen.Error)
	}
	return r, seen
}

func TestACopyThePanelStoppedInIsTakenAway(t *testing.T) {
	later := time.Now().Add(time.Second)
	half := hostaccounts.Account{ID: fmt.Sprintf("%032x", 2), Username: "test", Domain: "test.example.com", State: "active", Revision: 3, CreatedAt: later}

	// It knew the account, and had made the database.
	f, acc := copyFixture(t)
	acc.accounts = append(acc.accounts, half)
	acc.away = 2
	f.dbs.server["database test_wp"], f.dbs.server["user test_wp"] = true, true
	f.dbs.existing = []dbhost.Database{{Name: "test_wp", Owner: "test"}, {Name: "example_wp", Owner: "example"}}
	f.dbs.users = []dbhost.User{{Name: "test_wp", Owner: "test"}}
	r, seen := cutShort(t, f, acc, func(j *Job) { j.CopyOf.made.AccountID, j.Username = half.ID, "test" })
	if seen.Error.Next != copyClearing {
		t.Errorf("at first: %q", seen.Error.Next)
	}
	r.ClearCopies()
	waitFor(t, func() bool { j, _ := r.Get(seen.ID); return !j.unfinishedCopy() })
	if j, _ := r.Get(seen.ID); j.Error.Next != copyCleared || j.State != StateFailed {
		t.Errorf("at last: %s %q", j.State, j.Error.Next)
	}
	onlySource(t, f, acc)

	// It had asked for the account and never learnt its ID.
	f, acc = copyFixture(t)
	acc.accounts = append(acc.accounts, half)
	r, seen = cutShort(t, f, acc, func(*Job) {})
	r.ClearCopies()
	waitFor(t, func() bool { j, _ := r.Get(seen.ID); return !j.unfinishedCopy() })
	onlySource(t, f, acc)

	// It had asked, and no account came of it: that is known after a while.
	f, acc = copyFixture(t)
	r, seen = cutShort(t, f, acc, func(*Job) {})
	if !r.clearCopiesOnce() {
		t.Error("the account can still come, and nobody waits for it")
	}
	if _, err := r.store.update(seen.ID, func(j *Job) error {
		j.CopyOf.made.Asked = timestamp(time.Now().Add(-makingLimit - time.Minute))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if r.clearCopiesOnce() {
		t.Error("the job waits for an account that never came")
	}
	onlySource(t, f, acc)

	// It had made nothing yet.
	f, acc = copyFixture(t)
	r, seen = cutShort(t, f, acc, func(j *Job) { j.CopyOf.made = nil })
	if seen.Error.Next != copyCleared || seen.unfinishedCopy() || r.clearCopiesOnce() {
		t.Errorf("nothing was made: %q", seen.Error.Next)
	}
}

// What has the name of half a copy and is not one stays.
func TestClearingTakesNothingElse(t *testing.T) {
	now := time.Now()
	test := hostaccounts.Account{ID: fmt.Sprintf("%032x", 2), Username: "test", Domain: "test.example.com", State: "active", Revision: 3, CreatedAt: now.Add(time.Second)}
	stays := func(name string, account hostaccounts.Account, change func(*Job), old bool) {
		t.Helper()
		f, acc := copyFixture(t)
		acc.accounts = append(acc.accounts, account)
		f.dbs.server["database test_wp"] = true
		f.dbs.existing = []dbhost.Database{{Name: "test_wp", Owner: "test"}}
		r, _ := cutShort(t, f, acc, func(j *Job) {
			change(j)
			if j.CopyOf.made.Asked != "" && !old {
				j.CopyOf.made.Asked = timestamp(now.Add(-time.Hour))
			}
		})
		r.clearCopiesOnce()
		if len(acc.accounts) != 2 || slices.ContainsFunc(acc.calls, func(c string) bool { return strings.HasPrefix(c, "delete") }) {
			t.Errorf("%s: %v", name, acc.calls)
		}
		if old && !f.dbs.server["database test_wp"] {
			t.Errorf("%s: its database was dropped", name)
		}
	}
	earlier := test
	earlier.CreatedAt = now.Add(-time.Hour)
	stays("an older account", earlier, func(*Job) {}, false)
	other := test
	other.Domain = "other.example"
	stays("another domain", other, func(*Job) {}, false)
	// A backup of the panel from days ago says the copy is being made; it was
	// finished since, and is in use.
	stays("a record from days ago", test, func(j *Job) {
		j.CopyOf.made.AccountID = test.ID
		j.UpdatedAt = timestamp(now.Add(-48 * time.Hour))
	}, true)
}

func TestACopyGoesToWhoHasItsWebsite(t *testing.T) {
	f, _ := copyFixture(t)
	type asked struct {
		f                 For
		copyOf, accountID string
	}
	var got []asked
	answer := errors.New("the panel's state cannot be written")
	f.runner.GiveWith(func(who For, copyOf, accountID string) (string, string, error) {
		got = append(got, asked{who, copyOf, accountID})
		return GivenReseller, "", answer
	})
	done := f.runJob(t, copyInput("test.example.com"))
	want := asked{For{}, originalID, done.Result.AccountID}
	if len(got) != 1 || got[0] != want || !done.ungiven() {
		t.Fatalf("asked %+v, want %+v", got, want)
	}
	// It is asked again, and not once more when it is done.
	answer = nil
	f.runner.giveFinished()
	f.runner.giveFinished()
	if done, _ = f.runner.Get(done.ID); len(got) != 2 || done.ungiven() {
		t.Fatalf("asked %d times, ungiven %v", len(got), done.ungiven())
	}

	// A reseller's copy names the reseller and the website.
	in := copyInput("two.example.com")
	d := &desk{most: 5}
	job, err := f.runner.StartFor(context.Background(), in, "customer:agency", d.asked(agency))
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	job, _ = f.runner.Get(job.ID)
	if last := got[len(got)-1]; last != (asked{agency, originalID, job.Result.AccountID}) || job.For.Given != GivenReseller {
		t.Fatalf("asked %+v", last)
	}
}

func TestAResellerReadsWhyItsWebsiteCannotBeCopied(t *testing.T) {
	read := func(err error) Job {
		f, acc := copyFixture(t)
		acc.checkErr = err
		d := &desk{most: 5}
		job, serr := f.runner.StartFor(context.Background(), copyInput("test.example.com"), "customer:agency", d.asked(agency))
		if serr != nil {
			t.Fatal(serr)
		}
		f.runner.Wait()
		seen, _ := f.runner.JobFor(agency, job.ID)
		return seen
	}
	seen := read(&hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyMultisite})
	if !strings.Contains(seen.Error.Why, "multisite") || seen.Error.Technical != "" || seen.Steps[0].Message != seen.Error.Why {
		t.Errorf("its own website's reason: %+v, step %q", seen.Error, seen.Steps[0].Message)
	}
	seen = read(&hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyStart, Detail: "secret detail"})
	if strings.Contains(seen.Error.Next, "Technical details") || strings.Contains(fmt.Sprintf("%+v %+v", seen, seen.Error), "secret detail") {
		t.Errorf("what its WordPress said: %+v", seen.Error)
	}
	for _, err := range []error{&hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyServerSpace, Need: 5 << 30, Free: 1 << 30}, hostaccounts.ErrUnavailable} {
		seen = read(err)
		for _, word := range []string{"5 GB", "sifruno-broker", "Panel helper"} {
			if strings.Contains(seen.Error.Why+seen.Error.Next+seen.Steps[0].Message, word) {
				t.Errorf("%v: the reseller reads %q in %+v", err, word, seen.Error)
			}
		}
	}
}

// A panel that is stopped does not wait for a copy, which can take hours, and
// another website that is asked for meanwhile is told what it waits for.
func TestACopyIsNotWaitedFor(t *testing.T) {
	f, acc := copyFixture(t)
	release := make(chan struct{})
	started := make(chan struct{})
	acc.copyF = func(context.Context) error { close(started); <-release; return nil }
	if _, err := f.runner.Start(context.Background(), copyInput("test.example.com"), "local-operator"); err != nil {
		t.Fatal(err)
	}
	<-started
	begun := time.Now()
	f.runner.Settle(5 * time.Second)
	if took := time.Since(begun); took > time.Second {
		t.Errorf("the panel waited %s", took)
	}
	if _, err := f.runner.Start(context.Background(), input("other.example"), "local-operator"); err == nil || !strings.Contains(err.Error(), "test copy") {
		t.Errorf("another website: %v", err)
	}
	close(release)
	f.runner.Wait()
}

// A copy that failed keeps the next copy of the same website waiting for a few
// minutes, and says why; other websites are not kept waiting, and a copy that
// succeeds lets the next one start at once.
func TestAFailedCopyWaitsBeforeTheNext(t *testing.T) {
	f, acc := copyFixture(t)
	acc.copyErr = &hostaccounts.WordPressCopyError{Reason: hostaccounts.CopySlowRun, Detail: "addresses"}
	if done := f.runJob(t, copyInput("test.example.com")); done.State != StateFailed {
		t.Fatalf("%+v", done)
	}
	acc.calls = nil
	_, err := f.runner.Start(context.Background(), copyInput("test.example.com"), "local-operator")
	var refused *Refusal
	if !errors.As(err, &refused) || !errors.Is(refused.Reason, ErrConflict) || !strings.Contains(refused.Detail, "The last test copy of example.com failed") || !strings.Contains(refused.Detail, "after 5 minutes") {
		t.Fatalf("a copy right after: %v", err)
	}
	for _, call := range acc.calls {
		if call != "list" {
			t.Errorf("%q was called", call)
		}
	}
	if done := f.runJob(t, input("other.example")); done.State != StateSucceeded {
		t.Fatalf("another website waits: %+v", done.Error)
	}

	// After the wait, and after a copy that succeeded, nothing waits.
	f.runner.mu.Lock()
	f.runner.resting[originalID] = time.Now().Add(-time.Second)
	f.runner.mu.Unlock()
	acc.copyErr = nil
	if done := f.runJob(t, copyInput("test.example.com")); done.State != StateSucceeded {
		t.Fatalf("after the wait: %+v", done.Error)
	}
	f.runner.copyEnded(originalID, true)
	f.runner.copyEnded(originalID, false)
	if left := f.runner.restLeft(originalID); left != 0 || len(f.runner.resting) != 0 {
		t.Errorf("after a copy that succeeded: %s, %v", left, f.runner.resting)
	}
}

// A copy that ran out of one of its limits says which, why, and what to do.
func TestASlowCopySaysWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		err  *hostaccounts.WordPressCopyError
		says string
	}{
		{&hostaccounts.WordPressCopyError{Reason: hostaccounts.CopySlowRun, Detail: "addresses"}, "took longer than 15 minutes changing the addresses"},
		{&hostaccounts.WordPressCopyError{Reason: hostaccounts.CopySlowRun, Detail: "finish"}, "took longer than 15 minutes closing it to search engines"},
		{&hostaccounts.WordPressCopyError{Reason: hostaccounts.CopySlowDump, Detail: "max_statement_time exceeded"}, "stopped after 10 minutes on one table"},
		{&hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyTooLong}, "took longer than 3 hours"},
	} {
		f, acc := copyFixture(t)
		acc.copyErr = tc.err
		done := f.runJob(t, copyInput("test.example.com"))
		if done.State != StateFailed || !strings.Contains(done.Error.Why, tc.says) || !strings.Contains(done.Error.Next, "after a few minutes") || !strings.HasPrefix(done.Error.Technical, tc.err.Reason) {
			t.Errorf("%s: %+v", tc.err.Reason, done.Error)
		}
		onlySource(t, f, acc)
	}
}
