package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Run now: one saved cron job, started once by the broker, apart from its
// schedule (README, Scheduled jobs). The caller never names a command: it
// names a job of the account's saved list (CronJobID) and the account's
// revision that list was read at, and the broker takes the command from its
// own store and runs it as the account's user through cron_run.sh, as the
// job's crontab line does.

// CronNowLimit is how long a run that Run now started may take. systemd ends
// every process of it then, whether the broker runs or not.
const CronNowLimit = 15 * time.Minute

// ErrCronRunning: the job runs now, by its schedule or by Run now, so it was
// not started again.
var ErrCronRunning = errors.New("the cron job is running already")

// CronJobID names a saved job by what it is: the name of its run record.
func CronJobID(j CronJob) string { return cronRecordName(j) }

// CronNowInput names the job to run. Request is a new random value for each
// press, so that a request which is sent again starts nothing more.
type CronNowInput struct {
	Job              string `json:"job"`
	ExpectedRevision uint64 `json:"expected_revision"`
	Request          string `json:"request"`
}

// CronNowService is the broker's Run now. Like CronService it is separate
// from Service; callers assert for it.
type CronNowService interface {
	RunCronNow(ctx context.Context, id string, in CronNowInput, actor string) (CronResult, error)
}

func validCronNow(id string, in CronNowInput, actor string) bool {
	return idPattern.MatchString(id) && cronNowJobPattern(in.Job) && in.ExpectedRevision > 0 && idPattern.MatchString(in.Request) && validText(actor, 120)
}

func cronNowJobPattern(s string) bool {
	if len(s) != cronNameLength {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// RunCronNow starts one saved job. It answers as soon as the job runs, and
// does not wait for its end: the account's job list says how it went.
// ErrNotFound is also what a broker from before Run now answers.
func (c *client) RunCronNow(ctx context.Context, id string, in CronNowInput, actor string) (CronResult, error) {
	if !validCronNow(id, in, actor) {
		return CronResult{}, ErrInvalid
	}
	var out CronResult
	err := c.exchange(ctx, c.http, "POST", "/v1/accounts/"+id+"/cron/run", struct {
		Input CronNowInput `json:"input"`
		Actor string       `json:"actor"`
	}{in, actor}, MaxRequestBytes, &out, maxCronResponseBytes)
	if err != nil {
		return CronResult{}, err
	}
	if out.Account.ID != id || len(out.Jobs) > MaxCronJobs {
		return CronResult{}, ErrUnavailable
	}
	return out, nil
}

var _ CronNowService = (*client)(nil)

// ---- The store's side ---------------------------------------------------------

const (
	// cronNowRemembered bounds the requests a broker remembers, and
	// cronNowKept is how long one counts as sent again.
	cronNowRemembered = 1000
	cronNowKept       = time.Hour
)

// runCronNow checks and starts under the broker lock, which is what keeps two
// presses, and a suspend or a delete, apart: a suspend that comes after finds
// the run's processes under the account's user and ends them. The wait under
// the lock is only until the run is there (StartCronNow).
func (s *store) runCronNow(ctx context.Context, id string, in CronNowInput, actor string) (CronResult, error) {
	if ctx == nil || !validCronNow(id, in, actor) {
		return CronResult{}, ErrInvalid
	}
	if snapshotReentry(ctx, s) {
		return CronResult{}, ErrConflict
	}
	var out CronResult
	_, err := s.homeReady(ctx, id, true, func(r record) error {
		if r.Account.Revision != in.ExpectedRevision {
			return ErrConflict
		}
		jobs, err := s.cronJobs(id, r.Cron)
		if err != nil {
			return ErrRecovery
		}
		at := slices.IndexFunc(jobs, func(j CronJob) bool { return cronRecordName(j) == in.Job })
		if at < 0 {
			return ErrConflict
		}
		if now := time.Now(); now.Sub(s.cronNowSeen[id+in.Request]) >= cronNowKept {
			if err := s.startCronNow(ctx, r, jobs, jobs[at]); err != nil {
				return err
			}
			if len(s.cronNowSeen) >= cronNowRemembered || s.cronNowSeen == nil {
				s.cronNowSeen = map[string]time.Time{}
			}
			s.cronNowSeen[id+in.Request] = now
		}
		out = cronResult(r.Account, jobs)
		return nil
	})
	if err != nil {
		return CronResult{}, err
	}
	return out, nil
}

func (s *store) startCronNow(ctx context.Context, r record, jobs []CronJob, job CronJob) error {
	// Without the file that records, how the run went could not be shown.
	if s.native.InstallCronRun() != nil {
		return ErrUnavailable
	}
	// Saved means installed: a crontab changed outside the panel, or one from
	// before results were recorded, is saved again first.
	switch e := s.native.VerifyCron(r, renderCrontab(jobs)); {
	case errors.Is(e, ErrUnavailable):
		return e
	case e != nil:
		return ErrConflict
	}
	name := cronRecordName(job)
	records, since := s.native.CronRecords(r.Account, []string{name})
	if since == 0 || len(records) != 1 {
		return ErrUnavailable
	}
	if _, running := cronRunOf(records[0], since, time.Now()); running != "" {
		return ErrCronRunning
	}
	// The record is the website's own; systemd's unit is the broker's answer,
	// also after a restart of it.
	switch running, err := s.native.CronNowRunning(ctx, r, name); {
	case err != nil:
		return err
	case running:
		return ErrCronRunning
	}
	// Noted before the start, so that no run of Run now passes for one of the
	// schedule, whatever stops the broker in between.
	if s.noteCronNow(r.Account.ID, jobs, name, time.Now().Unix()) != nil {
		return ErrUnavailable
	}
	return s.native.StartCronNow(ctx, r, job)
}

// cronNowBucket holds, for each account, when Run now last started each of
// its jobs (seconds since 1970, by CronJobID). It is how the job list tells
// those runs from the schedule's own (CronRun.ByHand).
var cronNowBucket = []byte("hostaccounts-cron-now-v1")

const (
	// cronNowStarts is how many starts of a job are kept: the record shows
	// the run before while the newest goes on.
	cronNowStarts = 4
	// cronNowSlack is how much later than the broker's note the run's own
	// start may be: the programs before the command take a moment. A run of
	// the schedule that starts within it is taken for Run now too.
	cronNowSlack = 30
)

func (s *store) cronNowStartsOf(id string) map[string][]int64 {
	out := map[string][]int64{}
	_ = s.db.View(func(tx *bolt.Tx) error {
		if b := tx.Bucket(cronNowBucket); b != nil {
			if v := b.Get([]byte(id)); v != nil && json.Unmarshal(v, &out) != nil {
				out = map[string][]int64{}
			}
		}
		return nil
	})
	return out
}

// noteCronNow keeps the starts of the jobs there are, and this one.
func (s *store) noteCronNow(id string, jobs []CronJob, name string, at int64) error {
	old, kept := s.cronNowStartsOf(id), map[string][]int64{}
	for _, j := range jobs {
		if starts := old[cronRecordName(j)]; len(starts) > 0 {
			kept[cronRecordName(j)] = starts
		}
	}
	starts := append(kept[name], at)
	kept[name] = starts[max(0, len(starts)-cronNowStarts):]
	raw, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b, e := tx.CreateBucketIfNotExists(cronNowBucket)
		if e != nil {
			return e
		}
		return b.Put([]byte(id), raw)
	})
}

// byHand says whether a run that started then is one Run now started.
func byHand(starts []int64, started string) bool {
	t, err := time.Parse(time.RFC3339, started)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(starts, func(at int64) bool { return t.Unix() >= at && t.Unix() <= at+cronNowSlack })
}
