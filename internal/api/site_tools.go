package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
)

// A site's scheduled jobs, logs and usage, on its page. The hosting account
// service (the root broker) does the work; the panel checks, joins and
// explains. They sit under /api/v1/websites/, so the wizard's admission
// applies: an admin session, and for the jobs' POST also Origin, CSRF and
// the strict body check below.

// WebsiteCron is a site's Scheduled jobs section.
type WebsiteCron struct {
	Jobs       []WebsiteCronJob `json:"jobs"`
	MaxJobs    int              `json:"max_jobs" doc:"How many jobs a site may have."`
	ServerTime string           `json:"server_time" doc:"The server's clock, RFC 3339 with its UTC offset. Schedules run on this clock."`
	Revision   uint64           `json:"revision" doc:"The hosting account's revision. A change sends it back as expected_revision."`
	State      string           `json:"state" doc:"The hosting account's state. A suspended account runs no jobs."`
	Recorded   bool             `json:"recorded" doc:"false when the installed crontab keeps no record of how its jobs end, such as one from before an update. Saving the list again changes that, unless record_fault is true. No job then has a run here."`
	// RecordFault leaves out where the file is: a customer can read this.
	RecordFault bool `json:"record_fault,omitempty" doc:"true when this server could not write the file that keeps how jobs end. They run as usual; saving the list again tries once more."`
}

// WebsiteCronJob is one installed job.
type WebsiteCronJob struct {
	ID       string `json:"id" doc:"Names the job, by its schedule and command, for Run now."`
	Schedule string `json:"schedule" doc:"Five cron fields: minute, hour, day of month, month, day of week."`
	Command  string `json:"command" doc:"Run with /bin/sh as the hosting account's user, in its home."`
	NextRun  string `json:"next_run" doc:"When it runs next, RFC 3339 on the server's clock; empty when the schedule names no date that comes."`
	// The two below come from files in the website's home, which the website
	// can write itself: they are about its own jobs and nothing else.
	RunningSince string          `json:"running_since,omitempty" doc:"When the newest run started, while it goes on."`
	LastRun      *WebsiteCronRun `json:"last_run,omitempty" doc:"The newest run that is over; absent when none is known yet."`
}

// WebsiteCronRun is how one run of a job ended.
type WebsiteCronRun struct {
	Result   string `json:"result" enum:"worked,failed,stopped" doc:"stopped: it was ended before it could say how it went, such as by a restart of the server."`
	Started  string `json:"started" doc:"RFC 3339 on the server's clock."`
	Ended    string `json:"ended,omitempty" doc:"Absent for a stopped run."`
	ExitCode int    `json:"exit_code" doc:"0 for a run that worked or was stopped. A run that a signal ended has 128 and the signal's number."`
	Output   string `json:"output,omitempty" doc:"The last lines a failed run printed, at most 2000 bytes. They hold what the command wrote: show them as text."`
}

// WebsiteCronBody replaces the site's whole job list. The middleware has
// already checked its shape.
type WebsiteCronBody struct {
	Jobs             []WebsiteCronJobInput `json:"jobs" maxItems:"50" doc:"The whole list; an empty list removes every job."`
	ExpectedRevision uint64                `json:"expected_revision" minimum:"1" doc:"The revision the site entry had."`
}

// WebsiteCronJobInput is one job to install.
type WebsiteCronJobInput struct {
	Schedule string `json:"schedule" maxLength:"100" doc:"Five fields one space apart, each *, */step, a number, a range n-m or n-m/step, or a comma list of these. No names and no @ shortcuts."`
	Command  string `json:"command" maxLength:"1024" doc:"One line, without %, which cron turns into a new line, and not starting with - or *."`
}

// WebsiteCronRunBody asks for one saved job to be run now. It names the job;
// there is no command in it. The middleware has already checked its shape.
type WebsiteCronRunBody struct {
	Job              string `json:"job" doc:"The job's id, from the job list."`
	ExpectedRevision uint64 `json:"expected_revision" minimum:"1" doc:"The revision the job list had."`
	Request          string `json:"request" doc:"32 hexadecimal digits, new for each press. The same value sent again starts nothing more."`
}

// WebsiteLog is the end of one of a site's logs.
type WebsiteLog struct {
	Kind      string   `json:"kind" enum:"access,error"`
	Lines     []string `json:"lines" doc:"The last lines, oldest first, at most 200. They hold what visitors sent: show them as text."`
	Truncated bool     `json:"truncated" doc:"The log has earlier lines."`
	SizeBytes int64    `json:"size_bytes"`
	Missing   bool     `json:"missing" doc:"The site has no such log yet."`
}

// WebsiteUsage is a site's disk use and this month's traffic.
type WebsiteUsage struct {
	DiskUsedBytes   int64  `json:"disk_used_bytes"`
	DiskLimitBytes  int64  `json:"disk_limit_bytes" doc:"The account's disk quota; 0 when none is set."`
	TrafficMonth    string `json:"traffic_month" doc:"The month counted, YYYY-MM on the server's clock."`
	TrafficBytes    int64  `json:"traffic_bytes" doc:"Response bytes the site served this month, from its access log. Headers are not counted."`
	TrafficComplete bool   `json:"traffic_complete" doc:"false while earlier log lines are still being counted; the number can still grow."`
}

type websiteCronOutput struct{ Body WebsiteCron }
type websiteCronInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteCronBody
}
type websiteCronRunInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteCronRunBody
}
type websiteLogInput struct {
	AccountID string `path:"account_id"`
	Kind      string `path:"kind"`
}
type websiteLogOutput struct{ Body WebsiteLog }
type websiteUsageOutput struct{ Body WebsiteUsage }

const (
	siteToolsMissing   = "This server does not offer cron jobs, logs and usage for websites, so they cannot be shown or changed."
	siteToolsOff       = "The server's tools for reading a website are turned off, or did not answer, so this cannot be shown. Reload the page to try again."
	siteToolsNoAnswer  = "The server did not answer, so the panel cannot show this. Reload the page to try again."
	cronDamaged        = "This website's saved cron jobs do not check out, so none are shown. Ask whoever runs this server to check the hosting account."
	cronNotWritten     = "The cron jobs could not be saved, or the server did not answer, so the panel cannot tell whether they changed. Reload the page to see the jobs as they are now."
	siteLogKinds       = "A website has an access log and an error log; there is no other."
	websiteCronChanged = "Scheduled jobs changed on the website's page"
	cronBodyLimit      = 64 << 10
	cronRunBodyLimit   = 1 << 10

	cronNowOld       = "This server's Panel helper is from before Run now, so the job was not started. Its schedule goes on as before. Whoever runs this server needs to finish the update and restart the Panel helper, then try again."
	cronNowRunning   = "This job is running already, so it was not started again. Wait until it ends; the list then says how it went. A program the job left running counts too, for at most 15 minutes after a run that Run now started."
	cronNowRefused   = "The job was not started: the list of jobs changed, or the website is busy with an install or a restore. Reload the page. If it then says to save the jobs again, do that, and try again."
	cronNowSuspended = "The job was not started, because the website is suspended and runs no cron jobs. Resume the website first."
	cronNowUnsure    = "The server could not start the job, or did not answer, so the panel cannot tell whether it runs. Reload the page to see before you try again."
	usageListWait    = 4 * time.Second
)

var cronTooMany = fmt.Sprintf("A website can have at most %d cron jobs.", hostaccounts.MaxCronJobs)

var cronPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/cron(/run)?$`)

// allowedCronMutation is the jobs' POST and Run now's, whose bodies are
// checked by prepareCronJSON instead of the wizard's text-only rule.
func allowedCronMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && cronPath.MatchString(r.URL.Path)
}

// prepareCronJSON bounds and checks the jobs' body before Huma decodes it:
// JSON, at most 64 KiB, one object with exactly jobs and expected_revision,
// the revision a whole number, and jobs an array of at most 50 objects with
// exactly schedule and command, both text. Keys are compared exactly, since
// Go's decoder would take another case. Nothing from the body is echoed.
func prepareCronJSON(w http.ResponseWriter, r *http.Request) bool {
	if strings.HasSuffix(r.URL.Path, "/run") {
		return prepareCronRunJSON(w, r)
	}
	fail := func(status int, message string) bool {
		operator.WriteError(w, status, "invalid_request", message)
		return false
	}
	ct, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		return fail(415, "Send the request as JSON.")
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(io.LimitReader(r.Body, cronBodyLimit+1))
	if err != nil {
		return fail(400, "The request could not be read.")
	}
	if len(raw) > cronBodyLimit {
		return fail(413, "The request is larger than 64 KB.")
	}
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return fail(400, "The request must be one JSON object.")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return fail(400, "The request must be one JSON object.")
	}
	seen := map[string]bool{}
	for d.More() {
		t, _ := d.Token()
		key, _ := t.(string)
		if key != "jobs" && key != "expected_revision" {
			return fail(422, "The request has a field this form does not use. Send only jobs and expected_revision.")
		}
		if seen[key] {
			return fail(422, "The request has the field "+key+" more than once.")
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return fail(400, "The request must be one JSON object.")
		}
		if key == "expected_revision" {
			if !wholeNumber.Match(bytes.TrimSpace(value)) {
				return fail(422, "expected_revision must be a whole number.")
			}
			continue
		}
		if message := cronJobsShape(value); message != "" {
			return fail(422, message)
		}
	}
	if len(seen) != 2 {
		return fail(422, "The request needs jobs and expected_revision.")
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	return true
}

// prepareCronRunJSON bounds and checks Run now's body: one object with
// exactly job, expected_revision and request, each once and spelled so.
func prepareCronRunJSON(w http.ResponseWriter, r *http.Request) bool {
	const shape = "Send only job, expected_revision and request, each once."
	fail := func(status int) bool {
		operator.WriteError(w, status, "invalid_request", shape)
		return false
	}
	if ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || ct != "application/json" {
		return fail(415)
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(io.LimitReader(r.Body, cronRunBodyLimit+1))
	if err != nil || len(raw) > cronRunBodyLimit || !utf8.Valid(raw) || !json.Valid(raw) {
		return fail(400)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return fail(400)
	}
	seen := map[string]bool{}
	for d.More() {
		t, _ := d.Token()
		key, _ := t.(string)
		var value json.RawMessage
		if seen[key] || d.Decode(&value) != nil {
			return fail(422)
		}
		seen[key] = true
		var text string
		switch key {
		case "job", "request":
			if json.Unmarshal(value, &text) != nil || !cronRunValue.MatchString(text) {
				return fail(422)
			}
		case "expected_revision":
			if !wholeNumber.Match(bytes.TrimSpace(value)) {
				return fail(422)
			}
		default:
			return fail(422)
		}
	}
	if len(seen) != 3 {
		return fail(422)
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	return true
}

// cronRunValue is a job's id or a press's value: hexadecimal, never a command.
var cronRunValue = regexp.MustCompile(`^[a-f0-9]{16,32}$`)

// cronJobsShape checks the jobs array's shape; "" when it is right.
func cronJobsShape(raw json.RawMessage) string {
	const shape = "jobs must be a list of at most 50 jobs, each with exactly a schedule and a command, both text."
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('[') {
		return shape
	}
	for n := 0; d.More(); n++ {
		if n >= hostaccounts.MaxCronJobs {
			return shape
		}
		if t, err := d.Token(); err != nil || t != json.Delim('{') {
			return shape
		}
		seen := map[string]bool{}
		for d.More() {
			t, _ := d.Token()
			key, _ := t.(string)
			if (key != "schedule" && key != "command") || seen[key] {
				return shape
			}
			seen[key] = true
			if v, err := d.Token(); err != nil {
				return shape
			} else if _, ok := v.(string); !ok {
				return shape
			}
		}
		if t, err := d.Token(); err != nil || t != json.Delim('}') || len(seen) != 2 {
			return shape
		}
	}
	return ""
}

func registerSiteTools(a huma.API, o Options) {
	get := func(id, path string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodGet, Path: path, SkipValidateParams: true}
	}
	tools := func(ctx context.Context, id string) (hostaccounts.SiteToolsService, Website, hostaccounts.Account, error) {
		site, account, err := findWebsite(ctx, o, id)
		if err != nil {
			return nil, Website{}, hostaccounts.Account{}, err
		}
		if site.State == partlyDeleted {
			return nil, Website{}, hostaccounts.Account{}, huma.Error409Conflict(websitePartly)
		}
		t, ok := o.Accounts.(hostaccounts.SiteToolsService)
		if !ok {
			return nil, Website{}, hostaccounts.Account{}, huma.Error503ServiceUnavailable(siteToolsMissing, errors.New("account service: no cron, log and usage operations; update Sifruno, then restart the Panel helper (sifruno-broker)"))
		}
		return t, site, account, nil
	}
	huma.Register(a, get("get-website-cron", "/api/v1/websites/sites/{account_id}/cron"), func(ctx context.Context, in *websiteInput) (*websiteCronOutput, error) {
		t, _, account, err := tools(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		res, err := t.Cron(ctx, account.ID)
		if err != nil {
			return nil, siteToolsReadError(err, cronDamaged)
		}
		return &websiteCronOutput{Body: websiteCron(res)}, nil
	})
	huma.Register(a, huma.Operation{OperationID: "set-website-cron", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/cron", MaxBodyBytes: cronBodyLimit, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}, func(ctx context.Context, in *websiteCronInput) (*websiteCronOutput, error) {
		t, _, account, err := tools(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		switch {
		case in.Body.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case in.Body.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		case account.State == "recovery_required":
			return nil, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
		case len(in.Body.Jobs) > hostaccounts.MaxCronJobs:
			return nil, huma.Error422UnprocessableEntity(cronTooMany)
		}
		jobs := make([]hostaccounts.CronJob, len(in.Body.Jobs))
		for i, j := range in.Body.Jobs {
			jobs[i] = hostaccounts.CronJob{Schedule: j.Schedule, Command: j.Command}
			if problem := hostaccounts.CronJobProblem(jobs[i]); problem != "" {
				return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("Job %d: %s", i+1, problem))
			}
		}
		res, err := t.SetCron(ctx, account.ID, hostaccounts.CronInput{Jobs: jobs, ExpectedRevision: in.Body.ExpectedRevision, Reason: websiteCronChanged}, siteActor(ctx))
		if err != nil {
			if errors.Is(err, hostaccounts.ErrUnavailable) {
				return nil, huma.Error503ServiceUnavailable(cronNotWritten, errors.New("account service: "+err.Error()))
			}
			return nil, websiteChangeError(err, "")
		}
		return &websiteCronOutput{Body: websiteCron(res)}, nil
	})
	huma.Register(a, huma.Operation{OperationID: "run-website-cron", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/cron/run", MaxBodyBytes: cronRunBodyLimit, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}, func(ctx context.Context, in *websiteCronRunInput) (*websiteCronOutput, error) {
		_, _, account, err := tools(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		switch {
		case in.Body.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case account.State == "suspended":
			return nil, huma.Error409Conflict(cronNowSuspended)
		case account.State == "recovery_required":
			return nil, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
		case in.Body.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		}
		t, ok := o.Accounts.(hostaccounts.CronNowService)
		if !ok {
			return nil, huma.Error503ServiceUnavailable(cronNowOld, errors.New("account service: no operation to run a cron job now"))
		}
		res, err := t.RunCronNow(ctx, account.ID, hostaccounts.CronNowInput{Job: in.Body.Job, ExpectedRevision: in.Body.ExpectedRevision, Request: in.Body.Request}, siteActor(ctx))
		if err != nil {
			return nil, cronNowError(err)
		}
		return &websiteCronOutput{Body: websiteCron(res)}, nil
	})
	huma.Register(a, get("get-website-log", "/api/v1/websites/sites/{account_id}/logs/{kind}"), func(ctx context.Context, in *websiteLogInput) (*websiteLogOutput, error) {
		if in.Kind != "access" && in.Kind != "error" {
			return nil, huma.Error404NotFound(siteLogKinds)
		}
		t, _, account, err := tools(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		tail, err := t.SiteLog(ctx, account.ID, in.Kind)
		if err != nil {
			return nil, siteToolsReadError(err, siteToolsNoAnswer)
		}
		return &websiteLogOutput{Body: WebsiteLog{Kind: tail.Kind, Lines: tail.Lines, Truncated: tail.Truncated, SizeBytes: tail.Size, Missing: tail.Missing}}, nil
	})
	huma.Register(a, get("get-website-usage", "/api/v1/websites/sites/{account_id}/usage"), func(ctx context.Context, in *websiteInput) (*websiteUsageOutput, error) {
		t, _, account, err := tools(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		u, err := t.SiteUsage(ctx, account.ID)
		if err != nil {
			return nil, siteToolsReadError(err, siteToolsNoAnswer)
		}
		return &websiteUsageOutput{Body: *websiteUsage(u)}, nil
	})
}

// cronNowError explains why Run now started nothing. The website is known by
// now, so "not found" is the answer of a Panel helper without the operation.
func cronNowError(err error) error {
	technical := errors.New("account service: " + err.Error())
	switch {
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error503ServiceUnavailable(cronNowOld, technical)
	case errors.Is(err, hostaccounts.ErrCronRunning):
		return huma.Error409Conflict(cronNowRunning, technical)
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(cronNowRefused, technical)
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(websiteRecovery, technical)
	default:
		return huma.Error503ServiceUnavailable(cronNowUnsure, technical)
	}
}

// siteToolsReadError explains a failed read; recovery is what the read
// itself says when its record does not check out.
func siteToolsReadError(err error, recovery string) error {
	technical := errors.New("account service: " + err.Error())
	switch {
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(websiteNotFound, technical)
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(recovery, technical)
	case errors.Is(err, hostaccounts.ErrUnavailable):
		// Its web operation is off (hostbroker runs without --web-user), or
		// it did not answer: Technical details say which to look for.
		return huma.Error503ServiceUnavailable(siteToolsOff, errors.New("account service: "+err.Error()+"; its web operation may be off (hostbroker runs without --web-user)"))
	default:
		return huma.Error503ServiceUnavailable(siteToolsNoAnswer, technical)
	}
}

func websiteCron(res hostaccounts.CronResult) WebsiteCron {
	out := WebsiteCron{Jobs: make([]WebsiteCronJob, 0, len(res.Jobs)), MaxJobs: hostaccounts.MaxCronJobs, ServerTime: res.ServerTime, Revision: res.Account.Revision, State: res.Account.State, Recorded: res.Recorded, RecordFault: res.RecordFault}
	for _, j := range res.Jobs {
		job := WebsiteCronJob{ID: hostaccounts.CronJobID(j.CronJob), Schedule: j.Schedule, Command: j.Command, NextRun: j.NextRun, RunningSince: j.RunningSince}
		if run := j.LastRun; run != nil {
			job.LastRun = &WebsiteCronRun{Result: run.Result, Started: run.Started, Ended: run.Ended, ExitCode: run.ExitCode, Output: run.Output}
		}
		out.Jobs = append(out.Jobs, job)
	}
	return out
}

func websiteUsage(u hostaccounts.SiteUsage) *WebsiteUsage {
	return &WebsiteUsage{DiskUsedBytes: u.DiskUsedKiB << 10, DiskLimitBytes: u.DiskLimitKiB << 10, TrafficMonth: u.TrafficMonth, TrafficBytes: u.TrafficBytes, TrafficComplete: u.TrafficComplete}
}

// listUsage is every account's usage for the Websites list, by account ID,
// or nil when the account service cannot say within a few seconds: the list
// then shows the sites without it.
func listUsage(ctx context.Context, o Options) map[string]*WebsiteUsage {
	t, ok := o.Accounts.(hostaccounts.SiteToolsService)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, usageListWait)
	defer cancel()
	items, err := t.UsageAll(ctx)
	if err != nil {
		return nil
	}
	out := make(map[string]*WebsiteUsage, len(items))
	for _, u := range items {
		out[u.AccountID] = websiteUsage(u)
	}
	return out
}
