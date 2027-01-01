package wizard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sifruno/internal/acme"
	"sifruno/internal/hostaccounts"
)

var agency = For{Login: "agency", Since: "2026-12-01T10:00:00Z"}

// desk stands in for the panel's logins: how many websites the reseller agency
// has and may have, and which it was given.
type desk struct {
	mu        sync.Mutex
	has, most int
	given     []string
	err       error
	answer    string
}

func (d *desk) asked(f For) Asked {
	return Asked{
		For: f,
		Admit: func(take func(has, most int) error) error {
			d.mu.Lock()
			defer d.mu.Unlock()
			return take(d.has+len(d.given), d.most)
		},
		Free: func([]hostaccounts.Account) error { return nil },
	}
}

func (d *desk) give(f For, _, accountID string) (string, string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return "", "", d.err
	}
	if f.Login == agency.Login && !slices.Contains(d.given, accountID) {
		d.given = append(d.given, accountID)
	}
	if d.answer != "" {
		return d.answer, "because", nil
	}
	if f.Customer != "" {
		return GivenCustomer, "", nil
	}
	return GivenReseller, "", nil
}

func (f fixture) startFor(d *desk, who For, domain string) (Job, error) {
	return f.runner.StartFor(context.Background(), input(domain), "customer:"+who.Login, d.asked(who))
}

func TestAWebsiteForAResellerGoesOnItsListWhenItIsReady(t *testing.T) {
	f, d := newFixture(t), &desk{most: 2}
	f.runner.GiveWith(d.give)
	release := make(chan struct{})
	f.acc.installF = func(context.Context) error { <-release; return nil }
	who := agency
	who.Customer = "bakery"
	started, err := f.startFor(d, who, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if started.For == nil || *started.For != who {
		t.Fatalf("the job is for %+v", started.For)
	}
	if n := f.runner.Making(agency); n != 1 {
		t.Fatalf("%d being made", n)
	}
	if seen, ok := f.runner.JobFor(agency, started.ID); !ok || seen.State != StateRunning || len(d.given) != 0 {
		t.Fatalf("while it is made: %v %+v, given %v", ok, seen, d.given)
	}
	close(release)
	f.runner.Wait()
	done, _ := f.runner.Get(started.ID)
	if done.State != StateSucceeded || done.For.Given != GivenCustomer || !slices.Equal(d.given, []string{done.Result.AccountID}) {
		t.Fatalf("ready: %s, given %+v %v", done.State, done.For, d.given)
	}
	if n := f.runner.Making(agency); n != 0 {
		t.Fatalf("%d being made after it is on the list", n)
	}
	seen, ok := f.runner.JobFor(agency, started.ID)
	if !ok || seen.State != StateSucceeded || seen.Result == nil || seen.For.Since != "" || seen.For.Customer != "bakery" {
		t.Fatalf("the reseller reads %+v", seen)
	}

	// An admin's website is asked about by nobody, and is on nobody's list.
	f.runJob(t, input("admins.example"))
	if len(d.given) != 1 {
		t.Fatalf("an admin's website was given away: %v", d.given)
	}
	// Another login's job is one that does not exist, also for one that got
	// the name of the first later.
	for _, other := range []For{{Login: "rival", Since: agency.Since}, {Login: "agency", Since: "2026-12-02T10:00:00Z"}, {}} {
		if _, ok := f.runner.JobFor(other, started.ID); ok || len(f.runner.JobsFor(other)) != 0 {
			t.Errorf("%+v reads the job", other)
		}
	}
	if jobs := f.runner.JobsFor(agency); len(jobs) != 1 || jobs[0].ID != started.ID {
		t.Fatalf("its jobs: %+v", jobs)
	}
}

// What is being made counts, and so does what is made and not on the list
// yet; what failed does not.
func TestAResellerIsHeldToItsNumber(t *testing.T) {
	f, d := newFixture(t), &desk{has: 1, most: 2, err: errors.New("no disk")}
	f.runner.GiveWith(d.give)
	f.acc.webErr = hostaccounts.ErrConflict
	failed, err := f.startFor(d, agency, "failed.example")
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	if j, _ := f.runner.Get(failed.ID); j.State != StateFailed || f.runner.Making(agency) != 0 {
		t.Fatalf("a failed job counts: %s, %d being made", j.State, f.runner.Making(agency))
	}
	f.acc.webErr = nil
	first, err := f.startFor(d, agency, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	// The list could not be saved: the reseller sees a job that still runs,
	// and the website keeps its place.
	if seen, _ := f.runner.JobFor(agency, first.ID); seen.State != StateRunning || seen.Result != nil {
		t.Fatalf("before it is on the list: %+v", seen)
	}
	if _, err = f.startFor(d, agency, "more.example"); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "You have 1 website and 1 more being made, and your host lets you have 2 in all") {
		t.Fatalf("over its number: %v", err)
	}
	// Another reseller is held to its own.
	other := &desk{most: 1}
	if _, err = f.startFor(other, For{Login: "rival", Since: agency.Since}, "rival.example"); err != nil {
		t.Fatalf("another reseller: %v", err)
	}
	f.runner.Wait()
	// The disk is well again: reading the job is enough.
	d.mu.Lock()
	d.err = nil
	d.mu.Unlock()
	if seen, _ := f.runner.JobFor(agency, first.ID); seen.State != StateSucceeded || seen.Result == nil {
		t.Fatalf("after: %+v", seen)
	}
	if _, err = f.startFor(d, agency, "more.example"); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "You have 2 websites, and") {
		t.Fatalf("at its number: %v", err)
	}
	if got := len(f.runner.JobsFor(agency)); got != 2 {
		t.Fatalf("a refused website was recorded: %d jobs", got)
	}
}

// Two requests at once for the last place: one website is made. The one that
// comes second is refused also when the first is ready before it asks.
func TestTwoRequestsAtOnceForTheLastPlace(t *testing.T) {
	f, d := newFixture(t), &desk{most: 1}
	f.runner.GiveWith(d.give)
	var started atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if _, err := f.startFor(d, agency, fmt.Sprintf("site%d.example", i)); err == nil {
				started.Add(1)
			} else if !errors.Is(err, ErrConflict) {
				t.Errorf("refused with %v", err)
			}
		})
	}
	wg.Wait()
	f.runner.Wait()
	if n := started.Load(); n != 1 || len(d.given) != 1 {
		t.Fatalf("%d were started and %d given, for one place", n, len(d.given))
	}
}

func TestAResellerStartsAFewWebsitesAnHour(t *testing.T) {
	f, d := newFixture(t), &desk{most: 64}
	f.runner.GiveWith(d.give)
	f.acc.webErr = hostaccounts.ErrConflict // each fails, and takes no place
	var last Job
	for i := range maxStartsPerHour {
		job, err := f.startFor(d, agency, fmt.Sprintf("site%d.example", i))
		if err != nil {
			t.Fatalf("number %d: %v", i+1, err)
		}
		last = job
		f.runner.Wait()
	}
	if _, err := f.startFor(d, agency, "more.example"); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "last hour") {
		t.Fatalf("one more: %v", err)
	}
	// An admin and another reseller still get their turn.
	if _, err := f.runner.Start(context.Background(), input("admins.example"), "local-operator"); err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	if _, err := f.startFor(d, For{Login: "rival", Since: agency.Since}, "rival.example"); err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	if _, err := f.runner.store.update(last.ID, func(j *Job) error {
		j.CreatedAt = timestamp(time.Now().Add(-2 * time.Hour))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.startFor(d, agency, "more.example"); err != nil {
		t.Fatalf("an hour later: %v", err)
	}
	f.runner.Wait()
}

func TestAResellerWaitsForItsTurn(t *testing.T) {
	f, d := newFixture(t), &desk{most: 5}
	release := make(chan struct{})
	f.acc.installF = func(context.Context) error { <-release; return nil }
	if _, err := f.startFor(d, agency, "example.com"); err != nil {
		t.Fatal(err)
	}
	for _, who := range []For{agency, {Login: "rival"}} {
		// The same words for its own and somebody else's, whichever domain.
		if _, err := f.startFor(d, who, "example.com"); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "Wait a few minutes") || strings.Contains(err.Error(), "example.com") {
			t.Fatalf("%s: %v", who.Login, err)
		}
	}
	close(release)
	f.runner.Wait()
}

// What the logins or the domain rule refuse starts nothing and frees the slot.
func TestARefusedResellerStartsNothing(t *testing.T) {
	f, d := newFixture(t), &desk{most: 5}
	no := errors.New("no")
	asked := d.asked(agency)
	asked.Admit = func(func(int, int) error) error { return no }
	if _, err := f.runner.StartFor(context.Background(), input("example.com"), "customer:agency", asked); !errors.Is(err, no) {
		t.Fatalf("not admitted: %v", err)
	}
	asked = d.asked(agency)
	asked.Free = func(accounts []hostaccounts.Account) error { return no }
	if _, err := f.runner.StartFor(context.Background(), input("example.com"), "customer:agency", asked); !errors.Is(err, no) {
		t.Fatalf("a domain it may not use: %v", err)
	}
	if len(f.runner.List()) != 0 || f.runner.Making(agency) != 0 {
		t.Fatal("a refused start was recorded")
	}
	if _, err := f.startFor(d, agency, "example.com"); err != nil {
		t.Fatalf("the slot was kept: %v", err)
	}
	f.runner.Wait()
}

// The panel stops after the website was made and before it is on the list:
// its next start puts it there, once.
func TestARestartFinishesTheHandOver(t *testing.T) {
	f, d := newFixture(t), &desk{most: 2}
	job, err := f.startFor(d, agency, "example.com") // nobody gives: GiveWith was never reached
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	if j, _ := f.runner.Get(job.ID); j.State != StateSucceeded || j.For.Given != "" {
		t.Fatalf("before the restart: %s %+v", j.State, j.For)
	}
	for range 2 {
		store, err := OpenStore(f.dir)
		if err != nil {
			t.Fatal(err)
		}
		r := New(f.acc, f.dbs, store, nil)
		r.GiveWith(d.give)
		if j, _ := r.Get(job.ID); j.For.Given != GivenReseller || !slices.Equal(d.given, []string{j.Result.AccountID}) {
			t.Fatalf("after a restart: %+v, given %v", j.For, d.given)
		}
	}
}

// The release before this one reads the job file: it sets one with a field it
// does not know aside, and would then list and back up no website.
func TestAnOlderReleaseReadsTheJobs(t *testing.T) {
	f, d := newFixture(t), &desk{most: 2}
	f.runner.GiveWith(d.give)
	path, beside := filepath.Join(f.dir, storeFile), filepath.Join(f.dir, forFile)
	if _, err := f.runner.Start(context.Background(), input("first.example.com"), "local-operator"); err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	if _, err := os.Lstat(beside); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file for resellers without any: %v", err)
	}
	job, err := f.startFor(d, agency, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Jobs []map[string]json.RawMessage }
	if err = json.Unmarshal(raw, &file); err != nil || len(file.Jobs) != 2 {
		t.Fatalf("%d jobs, %v", len(file.Jobs), err)
	}
	for _, j := range file.Jobs {
		if _, ok := j["for"]; ok {
			t.Fatalf("the job file says whom a job is for: %s", raw)
		}
	}
	if info, err := os.Lstat(beside); err != nil || info.Mode().Perm() != storeFileMode {
		t.Fatalf("%v %v", info, err)
	}

	// Back on this release, after that one rewrote its own file.
	if err = os.WriteFile(path, append(raw, '\n'), storeFileMode); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	if j, _ := store.Get(job.ID); j.For == nil || !j.For.same(agency) || j.For.Given != GivenReseller {
		t.Fatalf("after coming back: %+v", j.For)
	}
}

// A record of whom the jobs are for that cannot be read costs the websites
// nothing: the panel starts, keeps it for a person, and they stay with the
// admin.
func TestADamagedResellerFileKeepsTheWebsites(t *testing.T) {
	for name, damaged := range map[string]string{
		"cut short":       `{"version":1,"jobs":{`,
		"another version": `{"version":2,"jobs":{}}`,
		"unknown field":   `{"version":1,"jobs":{},"more":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			f, d := newFixture(t), &desk{most: 2}
			var log strings.Builder
			old := logOutput
			logOutput = &log
			defer func() { logOutput = old }()
			job, err := f.startFor(d, agency, "example.com")
			if err != nil {
				t.Fatal(err)
			}
			f.runner.Wait()
			beside := filepath.Join(f.dir, forFile)
			if err = os.WriteFile(beside, []byte(damaged), storeFileMode); err != nil {
				t.Fatal(err)
			}
			store, err := OpenStore(f.dir)
			if err != nil {
				t.Fatal(err)
			}
			r := New(f.acc, f.dbs, store, nil)
			r.GiveWith(d.give)
			if j, ok := r.Get(job.ID); !ok || j.For != nil || len(r.Succeeded()) != 1 || len(d.given) != 0 {
				t.Fatalf("%+v, %d websites, given %v", j.For, len(r.Succeeded()), d.given)
			}
			if aside, _ := filepath.Glob(beside + ".corrupt-*"); len(aside) != 1 || !strings.Contains(log.String(), aside[0]) {
				t.Fatalf("set aside %v, said %q", aside, log.String())
			}
		})
	}
}

// Nothing starts for a reseller unless the panel can write down whom it is
// for: the finished website would be nobody's and count against nobody.
func TestNothingStartsWithoutTheResellerRecord(t *testing.T) {
	f, d := newFixture(t), &desk{most: 2}
	if err := os.Mkdir(filepath.Join(f.dir, forFile), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := f.startFor(d, agency, "example.com")
	if !errors.Is(err, ErrUnavailable) || len(f.acc.accounts) != 0 || f.runner.Making(agency) != 0 {
		t.Fatalf("%v, %d accounts, %d being made", err, len(f.acc.accounts), f.runner.Making(agency))
	}
}

// One that is deleted before it was given is given to nobody.
func TestADeletedWebsiteIsNotHandedOver(t *testing.T) {
	f, d := newFixture(t), &desk{most: 2}
	job, err := f.startFor(d, agency, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Wait()
	made, _ := f.runner.Get(job.ID)
	if _, err = f.runner.RemoveSite(context.Background(), made.Result.AccountID, "example.com", f.acc.accounts[0].Revision, "local-operator"); err != nil {
		t.Fatal(err)
	}
	f.runner.GiveWith(d.give)
	if len(d.given) != 0 || f.runner.Making(agency) != 0 {
		t.Fatalf("given %v, %d being made", d.given, f.runner.Making(agency))
	}
}

// A job the panel stopped in the middle of is no website: nobody gets one.
func TestAJobCutShortGivesNothing(t *testing.T) {
	f, d := newFixture(t), &desk{most: 2}
	j := newJob(strings.Repeat("a", 32), "example.com", "customer:agency", time.Now())
	j.For = &For{Login: agency.Login, Since: agency.Since}
	j.Steps[0].State, j.Steps[1].State = StepDone, StepRunning
	if err := f.runner.store.put(j); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	r := New(f.acc, f.dbs, store, nil)
	r.GiveWith(d.give)
	seen, ok := r.JobFor(agency, j.ID)
	if !ok || seen.State != StateFailed || seen.Error.What != restartWhat || seen.Error.Next != resellerLeft || seen.Error.Technical != "" {
		t.Fatalf("the reseller reads %+v", seen.Error)
	}
	if len(d.given) != 0 || r.Making(agency) != 0 {
		t.Fatalf("given %v, %d being made", d.given, r.Making(agency))
	}
}

// What the job says to who runs the server does not reach a reseller: names
// of others, the server's commands, and what its services answered.
func TestAResellerReadsNoServerWords(t *testing.T) {
	serverWords := []string{"journalctl", "sifruno-broker", "Hosting accounts", "somebody", "--acme-email", "install.sh", "secret detail", "since"}
	check := func(name string, j Job) Job {
		t.Helper()
		seen := j.ForReseller()
		raw, err := json.Marshal(seen)
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range serverWords {
			if strings.Contains(string(raw), word) {
				t.Errorf("%s: a reseller reads %q in %s", name, word, raw)
			}
		}
		if before, _ := json.Marshal(j); name != "" && !strings.Contains(string(before), "since") {
			t.Fatalf("%s: the job itself changed", name)
		}
		return seen
	}
	job := newJob(strings.Repeat("a", 32), "example.com", "customer:agency", time.Now())
	job.For = &For{Login: "agency", Since: agency.Since, Given: GivenReseller}
	job.State, job.Result = StateSucceeded, &Result{URL: "http://example.com/", AccountID: strings.Repeat("1", 32)}
	for i := range job.Steps {
		job.Steps[i].State, job.Steps[i].Message = StepDone, "done"
	}
	// While a failed job is being undone it still runs, with the failure
	// recorded already.
	undone := job.clone()
	undone.State, undone.Result, undone.For.Given = StateRunning, nil, ""
	undone.Steps[1].State, undone.Steps[1].Message, undone.Steps[1].Technical = StepFailed, "sifruno-broker did not answer", "journalctl -u sifruno-broker"
	undone.Error = &Failure{Step: undone.Steps[1].Name, What: "The website could not be made.", Why: "example.com was added to the hosting account somebody", Next: "Look at Hosting accounts", Technical: "secret detail"}
	if seen := check("while it is undone", undone); seen.State != StateRunning || seen.Error != nil || seen.Steps[1].Message != resellerWhy {
		t.Errorf("while it is undone a reseller reads %+v, %+v", seen.Error, seen.Steps[1])
	}
	ssl := func(message string) Job {
		j := job.clone()
		j.Steps[2].State, j.Steps[2].Message, j.Steps[2].Technical = StepSkipped, message, "the authority's answer"
		return j
	}
	for _, reason := range []acme.Reason{acme.ReasonContact, acme.ReasonNoAnswer, acme.ReasonRefused, acme.ReasonInstall} {
		if s := check(fmt.Sprint(reason), ssl(sslWhy(reason, "example.com"))).Steps[2]; s.Message != resellerNoHTTPS || s.Technical != "" {
			t.Errorf("%v: %+v", reason, s)
		}
	}
	for _, reason := range resellerSSL {
		if s := check(fmt.Sprint(reason), ssl(sslWhy(reason, "example.com"))).Steps[2]; s.Message != sslWhy(reason, "example.com") || s.Technical == "" {
			t.Errorf("%v is about its domain: %+v", reason, s)
		}
	}

	nobody := job.clone()
	nobody.For.Given, nobody.For.Why = GivenNobody, "somebody turned the login off"
	if j := check("nobody's", nobody); j.State != StateFailed || j.Result != nil || j.Error.What != resellerNotGiven {
		t.Errorf("kept by the admin: %+v", j)
	}

	failed := job.clone()
	failed.For.Given, failed.State, failed.Result = "", StateFailed, nil
	failed.Steps[0] = Step{Name: StepAccount, State: StepUndone, Message: "Removed after a later step failed."}
	failed.Steps[1] = Step{Name: StepWeb, State: StepFailed, Message: "example.com was added to the hosting account somebody", Technical: "secret detail"}
	failed.Steps[2], failed.Steps[3], failed.Steps[4] = Step{Name: StepSSL, State: StepSkipped}, Step{Name: StepDatabase, State: StepSkipped}, Step{Name: StepWordPress, State: StepSkipped}
	failed.Error = &Failure{Step: StepWeb, What: stepWhat[StepWeb], Why: "somebody", Next: recoveryNext("again"), Technical: "secret detail"}
	if j := check("failed", failed); j.Error.Step != StepWeb || j.Error.What != resellerWhat || j.Error.Next != resellerNext {
		t.Errorf("failed: %+v", j.Error)
	}
	failed.Steps[0].State = StepDone
	if j := check("left behind", failed); j.Error.Next != resellerLeft {
		t.Errorf("something is left: %+v", j.Error)
	}
}

// Stopping the panel waits for a website that is being made, and not for ever.
func TestSettleWaitsForAWebsite(t *testing.T) {
	f, d := newFixture(t), &desk{most: 2}
	f.runner.GiveWith(d.give)
	f.runner.Settle(time.Minute) // nothing is made
	release := make(chan struct{})
	f.acc.installF = func(context.Context) error { <-release; return nil }
	job, err := f.startFor(d, agency, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Settle(10 * time.Millisecond)
	if j, _ := f.runner.Get(job.ID); j.State != StateRunning {
		t.Fatalf("it ended by itself: %s", j.State)
	}
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	f.runner.Settle(time.Minute)
	if j, _ := f.runner.Get(job.ID); j.State != StateSucceeded || j.For.Given != GivenReseller {
		t.Fatalf("the panel would stop with it %s, given %+v", j.State, j.For)
	}
	f.runner.Wait()

	// A move can take hours: it is not waited for.
	move := newKindJob(strings.Repeat("b", 32), KindMigration, "", "local-operator", time.Now())
	if err := f.runner.store.put(move); err != nil {
		t.Fatal(err)
	}
	f.runner.running["migrate:x"] = move.ID
	if began := time.Now(); f.runner.makingOne() || time.Since(began) > time.Minute {
		t.Fatal("a move holds the stop up")
	}
}
