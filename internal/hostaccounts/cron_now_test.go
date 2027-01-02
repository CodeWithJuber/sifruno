package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

var cronNowJobs = []CronJob{{Schedule: "0 3 * * *", Command: "php ~/public_html/nightly.php"}, {Schedule: "* * * * *", Command: "true"}}

// runNowFixture is a website with two saved jobs.
func runNowFixture(t *testing.T) (*store, *fakeNative, Account) {
	t.Helper()
	s, f := webStore(t)
	a := createFixture(t, s)
	res, err := s.setCron(context.Background(), a.ID, CronInput{Jobs: cronNowJobs, ExpectedRevision: a.Revision, Reason: "Jobs"}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	return s, f, res.Account
}

func nowRequest(n int) string { return fmt.Sprintf("%032x", n) }

func nowInput(a Account, job CronJob, request int) CronNowInput {
	return CronNowInput{Job: CronJobID(job), ExpectedRevision: a.Revision, Request: nowRequest(request)}
}

func TestRunCronNowStartsTheSavedCommandOnce(t *testing.T) {
	s, f, a := runNowFixture(t)
	ctx := context.Background()
	before := recordFor(t, s, a.ID)
	res, err := s.runCronNow(ctx, a.ID, nowInput(a, cronNowJobs[0], 1), "admin")
	if err != nil || len(res.Jobs) != 2 || res.Account.Revision != a.Revision {
		t.Fatalf("%+v %v", res, err)
	}
	want := a.Username + ": " + cronNowJobs[0].Command
	if got := f.tools().nowStarts; len(got) != 1 || got[0] != want {
		t.Fatalf("started %q", got)
	}
	// Nothing of the account changes: no revision, no journal row.
	if recordFor(t, s, a.ID) != before {
		t.Fatal("a run changed the account's record")
	}
	// The same request sent again starts nothing, also when the run is over.
	f.tools().nowRunning = nil
	if _, err := s.runCronNow(ctx, a.ID, nowInput(a, cronNowJobs[0], 1), "admin"); err != nil || len(f.tools().nowStarts) != 1 {
		t.Fatalf("sent again: %v, started %q", err, f.tools().nowStarts)
	}
	// A new press after it ended starts it again.
	if _, err := s.runCronNow(ctx, a.ID, nowInput(a, cronNowJobs[0], 2), "admin"); err != nil || len(f.tools().nowStarts) != 2 {
		t.Fatalf("new press: %v, started %q", err, f.tools().nowStarts)
	}
	// A press while it runs is refused, and another job is not held up.
	if _, err := s.runCronNow(ctx, a.ID, nowInput(a, cronNowJobs[0], 3), "admin"); !errors.Is(err, ErrCronRunning) {
		t.Fatalf("running: %v", err)
	}
	if _, err := s.runCronNow(ctx, a.ID, nowInput(a, cronNowJobs[1], 4), "admin"); err != nil || len(f.tools().nowStarts) != 3 {
		t.Fatalf("other job: %v", err)
	}
}

// A run of the schedule that the website's record shows is not doubled.
func TestRunCronNowWaitsForTheSchedulesRun(t *testing.T) {
	s, f, a := runNowFixture(t)
	now := time.Now().Unix()
	f.tools().cronRecords = map[string]cronRecord{cronRecordName(cronNowJobs[0]): {Mark: []byte(fmt.Sprintf("4242 %d\n", now)), Alive: true}}
	f.tools().cronSince = now - 3600
	if _, err := s.runCronNow(context.Background(), a.ID, nowInput(a, cronNowJobs[0], 1), "admin"); !errors.Is(err, ErrCronRunning) || len(f.tools().nowStarts) != 0 {
		t.Fatalf("%v, started %q", err, f.tools().nowStarts)
	}
}

func TestRunCronNowRefuses(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		change func(*store, *fakeNative, Account, *CronNowInput)
		want   error
	}{
		"a stale revision": {func(_ *store, _ *fakeNative, _ Account, in *CronNowInput) { in.ExpectedRevision-- }, ErrConflict},
		"a job that is not saved": {func(_ *store, _ *fakeNative, _ Account, in *CronNowInput) {
			in.Job = CronJobID(CronJob{Schedule: "* * * * *", Command: "id"})
		}, ErrConflict},
		"a command as the job": {func(_ *store, _ *fakeNative, _ Account, in *CronNowInput) { in.Job = "rm -rf /home/x" }, ErrInvalid},
		"no request":           {func(_ *store, _ *fakeNative, _ Account, in *CronNowInput) { in.Request = "" }, ErrInvalid},
		"a crontab changed outside": {func(_ *store, f *fakeNative, a Account, _ *CronNowInput) {
			f.tools().crontabs[a.Username] = []byte("* * * * * id\n")
		}, ErrConflict},
		"an unusable crontab folder": {func(_ *store, f *fakeNative, _ Account, _ *CronNowInput) { f.tools().cronDirGone = true }, ErrUnavailable},
		"no recorder": {func(_ *store, f *fakeNative, _ Account, _ *CronNowInput) {
			f.tools().cronRunStuck, f.tools().cronRunGone = true, true
		}, ErrUnavailable},
		"systemd not answering": {func(_ *store, f *fakeNative, _ Account, _ *CronNowInput) { f.tools().nowProbe = ErrUnavailable }, ErrUnavailable},
		"a start that fails":    {func(_ *store, f *fakeNative, _ Account, _ *CronNowInput) { f.tools().nowFail = ErrUnavailable }, ErrUnavailable},
		"no web operation":      {func(s *store, _ *fakeNative, _ Account, _ *CronNowInput) { s.web = nil }, ErrUnavailable},
		"an install running":    {func(s *store, _ *fakeNative, a Account, _ *CronNowInput) { s.installing = map[string]bool{a.ID: true} }, ErrConflict},
	} {
		s, f, a := runNowFixture(t)
		in := nowInput(a, cronNowJobs[0], 1)
		tc.change(s, f, a, &in)
		if _, err := s.runCronNow(ctx, a.ID, in, "admin"); !errors.Is(err, tc.want) || len(f.tools().nowStarts) != 0 {
			t.Errorf("%s: %v, started %q", name, err, f.tools().nowStarts)
		}
	}
}

func TestRunCronNowOfASuspendedWebsite(t *testing.T) {
	s, f, a := runNowFixture(t)
	ctx := context.Background()
	a, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Hold"}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.runCronNow(ctx, a.ID, nowInput(a, cronNowJobs[0], 1), "admin"); !errors.Is(err, ErrConflict) || len(f.tools().nowStarts) != 0 {
		t.Fatalf("%v, started %q", err, f.tools().nowStarts)
	}
}

// The job list tells the runs of Run now from the schedule's own, and a
// delete takes the note of them along.
func TestCronRunNowIsMarkedByHand(t *testing.T) {
	s, f, a := runNowFixture(t)
	ctx := context.Background()
	if _, err := s.runCronNow(ctx, a.ID, nowInput(a, cronNowJobs[0], 1), "admin"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	list := func(started int64) []CronEntry {
		end := []byte(fmt.Sprintf("%d %d 3\nboom\x00", started, started))
		f.tools().cronRecords = map[string]cronRecord{cronRecordName(cronNowJobs[0]): {End: end}, cronRecordName(cronNowJobs[1]): {End: end}}
		f.tools().cronSince = now - 7200
		res, err := s.cron(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		s.addCronRuns(&res)
		return res.Jobs
	}
	jobs := list(now)
	if !jobs[0].LastRun.ByHand || jobs[1].LastRun.ByHand {
		t.Fatalf("%+v %+v", jobs[0].LastRun, jobs[1].LastRun)
	}
	if jobs := list(now + cronNowSlack + 5); jobs[0].LastRun.ByHand {
		t.Fatal("a later run of the schedule counts as run by hand")
	}
	if jobs := list(now - 60); jobs[0].LastRun.ByHand {
		t.Fatal("an earlier run of the schedule counts as run by hand")
	}
	// Starts of a job that was removed go.
	if err := s.noteCronNow(a.ID, cronNowJobs[1:], cronRecordName(cronNowJobs[1]), now); err != nil {
		t.Fatal(err)
	}
	if got := s.cronNowStartsOf(a.ID); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	for range cronNowStarts + 3 {
		_ = s.noteCronNow(a.ID, cronNowJobs, cronRecordName(cronNowJobs[1]), now)
	}
	if got := s.cronNowStartsOf(a.ID)[cronRecordName(cronNowJobs[1])]; len(got) != cronNowStarts {
		t.Fatalf("%v", got)
	}
	if _, err := s.delete(ctx, a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "Gone"}, "admin"); err != nil {
		t.Fatal(err)
	}
	var left []byte
	_ = s.db.View(func(tx *bolt.Tx) error { left = tx.Bucket(cronNowBucket).Get([]byte(a.ID)); return nil })
	if left != nil {
		t.Fatalf("left after the delete: %s", left)
	}
}

func TestCronRunNowRoute(t *testing.T) {
	s, f, a := runNowFixture(t)
	h := handler(s)
	call := func(method, body string) (int, string) {
		req := httptest.NewRequest(method, "http://unix/v1/accounts/"+a.ID+"/cron/run", strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	body := func(extra string, request int) string {
		return fmt.Sprintf(`{"input":{"job":%q,"expected_revision":%d,"request":%q%s},"actor":"admin"}`, CronJobID(cronNowJobs[0]), a.Revision, nowRequest(request), extra)
	}
	// A command in the request is refused, not ignored.
	if code, out := call("POST", body(`,"command":"id"`, 1)); code != http.StatusBadRequest {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := call("POST", body("", 1)); code != 200 || !strings.Contains(out, `"jobs"`) {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := call("POST", body("", 2)); code != http.StatusConflict || !strings.Contains(out, "cron_running") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _ := call("GET", ""); code != http.StatusNotFound {
		t.Fatalf("GET %d", code)
	}
	if len(f.tools().nowStarts) != 1 {
		t.Fatalf("started %q", f.tools().nowStarts)
	}
}
