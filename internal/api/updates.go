package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/updates"
	"sifruno/internal/version"
)

// Updates (docs/installation.md, Update Sifruno): an admin sees which
// Sifruno this server runs and the latest published release, and starts
// the update. The panel asks GitHub which release is the latest (through
// Options.Releases, kept for minutes) and the broker starts the updater
// for exactly that release (hostaccounts README, Updates); the updater
// outlives the panel, which the release's install.sh restarts. Admins
// only: a customer's session and an API token are refused.

const updatesPath = "/api/v1/updates"

// updateReason is the broker journal's reason for an update started here.
const updateReason = "Update started on the panel's Updates page"

// updateStatusWait bounds the broker's answer about the running or last
// update; updateStartWait its start, which returns once the updater runs.
const (
	updateStatusWait = 10 * time.Second
	updateStartWait  = 45 * time.Second
)

// UpdatesReport is the Updates page.
type UpdatesReport struct {
	Installed version.Info `json:"installed" doc:"The Sifruno this panel is: a release tag, dev (<commit>) for a development build, or unknown."`
	// Latest is nil when the panel has no release feed.
	Latest          *updates.Latest `json:"latest" doc:"The latest published release, as GitHub said when the panel last asked (at most every 5 minutes; 1 minute after a problem). state is found, none (no release published yet), unreachable, limited (GitHub's hourly limit) or unreadable."`
	UpdateAvailable bool            `json:"update_available" doc:"The latest release is one the update installs and is newer than this panel (any release, for a development build)."`
	CanUpdate       bool            `json:"can_update" doc:"This panel can start an update: the account service runs here."`
	Run             *UpdateRun      `json:"run" doc:"The running or last update on this server; null when none has run or the account service did not answer (run_problem says which)."`
	RunProblem      string          `json:"run_problem,omitempty" doc:"Why the state of the update could not be read, when it could not."`
}

// UpdateRun is the running or last update, as the broker reads it.
type UpdateRun struct {
	State      string    `json:"state" enum:"running,succeeded,failed,interrupted" doc:"interrupted: it stopped without writing its result (the server restarted, or its hour ran out)."`
	Tag        string    `json:"tag"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
	ExitStatus int       `json:"exit_status,omitempty" doc:"The updater's exit status, for a failed update."`
	Log        string    `json:"log,omitempty" doc:"The last lines of what the update printed, for Technical details."`
}

type updatesInput struct {
	Refresh bool `query:"refresh" doc:"Ask GitHub again (Check again), unless the panel asked less than 30 seconds ago."`
}

// UpdateStartBody names the release to install: the latest one.
type UpdateStartBody struct {
	Tag string `json:"tag" doc:"The latest release's tag, as GET /api/v1/updates named it, such as v1.2.3."`
}
type updateStartInput struct{ Body UpdateStartBody }
type updatesOutput struct{ Body UpdatesReport }

func isUpdatesPath(p string) bool { return p == updatesPath }

func allowedUpdatesMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == updatesPath
}

func registerUpdates(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-updates", Method: http.MethodGet, Path: updatesPath, SkipValidateParams: true,
		Summary:     "Which Sifruno is installed, and the latest release",
		Description: "Admins only: an admin's session (a customer's answers 403; an API token 403). The installed version, the latest release published on GitHub (asked from this server, at most every 5 minutes), whether an update is available, and the running or last update with the end of its log."},
		func(ctx context.Context, in *updatesInput) (*updatesOutput, error) {
			return &updatesOutput{Body: updatesReport(ctx, o, in.Refresh)}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "start-update", Method: http.MethodPost, Path: updatesPath, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Update Sifruno to the latest release",
		Description: "Admins only, with Origin and the CSRF header. Takes exactly the latest release's tag, which must be newer than this panel (409 otherwise). The account service starts the updater in a systemd unit of its own and answers once it runs; the update then downloads the release, checks it and runs its install.sh, which restarts the panel: it does not answer for a minute or two. One update runs at a time (409)."},
		func(ctx context.Context, in *updateStartInput) (*updatesOutput, error) {
			tag := in.Body.Tag
			service, ok := o.Accounts.(hostaccounts.UpdateService)
			if !ok || o.Releases == nil {
				return nil, huma.Error503ServiceUnavailable(cannotUpdate)
			}
			if !version.IsRelease(tag) {
				return nil, huma.Error422UnprocessableEntity("tag must be a release tag such as v1.2.3, as the Updates page shows it.")
			}
			latest := o.Releases.Latest(ctx, false)
			if latest.State != updates.Found || latest.Tag != tag {
				return nil, huma.Error409Conflict("Sifruno " + tag + " is not the latest release the panel knows of, so nothing was started. Press Check again, then update to the release it shows.")
			}
			if !newer(tag, version.Current()) {
				return nil, huma.Error409Conflict("This server already runs Sifruno " + version.Current().Version + ", which is not older than " + tag + ", so nothing was started.")
			}
			if _, admitted := requestPrincipal(ctx); !admitted {
				return nil, huma.Error403Forbidden("The panel could not tell who asked, so nothing was started. Sign in again, then try again.")
			}
			start, cancel := context.WithTimeout(ctx, updateStartWait)
			defer cancel()
			_, err := service.StartUpdate(start, hostaccounts.UpdateInput{Tag: tag, Reason: updateReason}, siteActor(ctx))
			var failed *hostaccounts.UpdateStartError
			switch {
			case err != nil && brokerNotConfigured(ctx, o.Accounts):
				return nil, huma.Error503ServiceUnavailable(cannotUpdate)
			case errors.As(err, &failed):
				return nil, huma.Error422UnprocessableEntity("The update to Sifruno "+tag+" did not start: systemd did not start the updater, or the updater the installer put in place failed its check. Nothing was changed. Update from the command line as docs/installation.md describes (Update Sifruno); Technical details has what systemd said.", errors.New("account service: "+failed.Detail))
			case errors.Is(err, hostaccounts.ErrConflict):
				return nil, huma.Error409Conflict("An update is already running on this server, and one runs at a time, so nothing else was started. Wait for it to finish; this page shows how it went.", errors.New("account service: "+err.Error()))
			case errors.Is(err, hostaccounts.ErrUpdateNotNewer):
				return nil, huma.Error409Conflict("The account service runs a release that is not older than "+tag+", so nothing was started. Reload the page: the panel may be about to restart on it.", errors.New("account service: "+err.Error()))
			case errors.Is(err, hostaccounts.ErrInvalid):
				return nil, huma.Error422UnprocessableEntity("The account service refused to start the update, so nothing was started. Update from the command line as docs/installation.md describes (Update Sifruno).", errors.New("account service: "+err.Error()))
			case err != nil:
				return nil, huma.Error503ServiceUnavailable("The account service did not answer, so the panel cannot tell whether the update started. Reload this page in a minute to see.", errors.New("account service: "+err.Error()))
			}
			return &updatesOutput{Body: updatesReport(ctx, o, false)}, nil
		})
}

// newer reports whether tag is newer than the installed Sifruno; any
// release is, for a build that is no release.
func newer(tag string, installed version.Info) bool {
	if !installed.Release {
		return true
	}
	order, ok := version.Compare(tag, installed.Version)
	return ok && order > 0
}

// noAccountService is why a panel without the account service has no
// Update now; cannotUpdate is its answer to one.
const (
	noAccountService = "The panel does not run with the account service here, so it cannot update the server or read an update's state."
	cannotUpdate     = "This panel cannot update the server: it does not run with the account service here. Update from the command line as docs/installation.md describes (Update Sifruno)."
)

// brokerNotConfigured reports a panel started without --accounts-socket.
// The client answers that without asking anyone.
func brokerNotConfigured(ctx context.Context, service hostaccounts.Service) bool {
	c, err := service.Capability(ctx)
	return err == nil && c.Reason == "linux_broker_not_configured"
}

func updatesReport(ctx context.Context, o Options, refresh bool) UpdatesReport {
	out := UpdatesReport{Installed: version.Current()}
	if o.Releases != nil {
		latest := o.Releases.Latest(ctx, refresh)
		out.Latest = &latest
		out.UpdateAvailable = latest.State == updates.Found && latest.Installable && newer(latest.Tag, out.Installed)
	}
	service, ok := o.Accounts.(hostaccounts.UpdateService)
	out.CanUpdate = ok && o.Releases != nil
	if !ok {
		out.RunProblem = noAccountService
		return out
	}
	read, cancel := context.WithTimeout(ctx, updateStatusWait)
	defer cancel()
	status, err := service.UpdateStatus(read)
	switch {
	case err != nil && brokerNotConfigured(read, o.Accounts):
		out.CanUpdate = false
		out.RunProblem = noAccountService
	case err != nil:
		out.RunProblem = "The account service did not answer, so the state of an update could not be read: " + strings.TrimPrefix(err.Error(), "hostaccounts: ") + "."
	case status.State != "none":
		out.Run = &UpdateRun{State: status.State, Tag: status.Tag, StartedAt: status.StartedAt, FinishedAt: status.FinishedAt, ExitStatus: status.ExitStatus, Log: status.Log}
	}
	return out
}
