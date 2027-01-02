package api

import (
	"context"
	"errors"
	"net/http"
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

const (
	updatesPath       = "/api/v1/updates"
	updatesHelperPath = updatesPath + "/helper"
)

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
	UpdateAvailable bool            `json:"update_available" doc:"The latest release is one the update installs and is newer than this panel. Always false for a development build or an unknown version: its commit cannot be ordered against a release tag offline, so no release is called an update for it."`
	// ReleaseInstallable is the separate signal for a development build.
	ReleaseInstallable bool       `json:"release_installable" doc:"A release can replace this development build: the install is a development build or unknown, and the latest release is one the update installs. This is not an update, because the release may be older than this build; installing it needs replace_development_build: true in the POST."`
	CanUpdate          bool       `json:"can_update" doc:"This panel can start an update: the Panel helper runs here."`
	Run                *UpdateRun `json:"run" doc:"The running or last update on this server; null when none has run or the Panel helper did not answer (run_problem says which)."`
	CanStartHelper     bool       `json:"can_start_helper,omitempty" doc:"Whether POST /api/v1/updates/helper can be tried now; only ever true while the Panel helper does not answer."`
	RunProblem         string     `json:"run_problem,omitempty" doc:"Why the state of the update could not be read, when it could not."`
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
	Tag                     string `json:"tag" doc:"The latest release's tag, as GET /api/v1/updates named it, such as v1.2.3."`
	ReplaceDevelopmentBuild bool   `json:"replace_development_build,omitempty" doc:"Say true to install the release over a development build (or an unknown version), knowing the release may be older than the build it replaces. Without it, a server that runs no release answers 409. Not needed on a server that runs a release."`
}
type updateStartInput struct{ Body UpdateStartBody }
type updatesOutput struct{ Body UpdatesReport }

func isUpdatesPath(p string) bool { return p == updatesPath || p == updatesHelperPath }

func allowedUpdatesMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && isUpdatesPath(r.URL.Path)
}

// HelperStartBody takes nothing: what runs is fixed.
type HelperStartBody struct{}
type helperStartInput struct{ Body HelperStartBody }

// HelperStart says that the panel is about to restart.
type HelperStart struct {
	Restarting bool `json:"restarting" doc:"Always true: the panel stops after this answer, and systemd starts it and the Panel helper again."`
}
type helperStartOutput struct{ Body HelperStart }

// helperStartAfter is how long a panel runs before it restarts for its
// helper. systemd gives up on a service that starts five times in five
// minutes, so presses one after the other must not stop the panel for good.
const helperStartAfter = 2 * time.Minute

// helperStartable reports whether this panel can restart itself now.
func helperStartable(o Options) bool {
	return o.RestartPanel != nil && time.Since(o.Started) >= helperStartAfter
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
		Description: "Admins only, with Origin and the CSRF header. Takes exactly the latest release's tag, which must be newer than this panel (409 otherwise). A server that runs a development build or an unknown version is never told a release is an update, so it answers 409 unless the request says replace_development_build: true, which installs the release even though it may be older than the build. The Panel helper starts the updater in a systemd unit of its own and answers once it runs; the update then downloads the release, checks it and runs its install.sh, which restarts the panel: it does not answer for a minute or two. One update runs at a time (409)."},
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
			installed := version.Current()
			switch {
			case !installed.Release && !in.Body.ReplaceDevelopmentBuild:
				return nil, huma.Error409Conflict(notARelease(installed)+", so Sifruno cannot tell whether "+tag+" is newer or older than it, and nothing was started. If you want "+tag+" to replace this build, choose Install "+tag+" instead on the Updates page.", errors.New("POST "+updatesPath+": replace_development_build is not true; installed "+installed.Version+", not a release"))
			case installed.Release && !newer(tag, installed):
				return nil, huma.Error409Conflict("This server already runs Sifruno " + installed.Version + ", which is not older than " + tag + ", so nothing was started.")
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
				busy := huma.Error409Conflict("An update is already running on this server, and one runs at a time, so nothing else was started. Wait for it to finish; this page shows how it went.", errors.New("account service: "+err.Error())).(*huma.ErrorModel)
				return nil, &siteProblem{ErrorModel: *busy, Code: updateRunning}
			case errors.Is(err, hostaccounts.ErrUpdateNotNewer):
				return nil, huma.Error409Conflict("The Panel helper runs a release that is not older than "+tag+", so nothing was started. Reload the page: the panel may be about to restart on it.", errors.New("account service: "+err.Error()))
			case errors.Is(err, hostaccounts.ErrInvalid):
				return nil, huma.Error422UnprocessableEntity("The Panel helper refused to start the update, so nothing was started. Update from the command line as docs/installation.md describes (Update Sifruno).", errors.New("account service: "+err.Error()))
			case err != nil:
				return nil, huma.Error503ServiceUnavailable("The Panel helper did not answer, so the panel cannot tell whether the update started. Reload this page in a minute to see.", errors.New("account service: "+err.Error()))
			}
			return &updatesOutput{Body: updatesReport(ctx, o, false)}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "start-panel-helper", Method: http.MethodPost, Path: updatesHelperPath, DefaultStatus: http.StatusAccepted, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Start a Panel helper that does not answer",
		Description: "Admins only, with Origin and the CSRF header and an empty JSON object. The panel has no root rights and cannot start the Panel helper. It can stop itself: systemd then starts the panel again and, with it, a helper that is stopped. So the panel does not answer for about a minute. A helper that answers is left alone (409). So is one when the panel itself started less than two minutes ago (409). A helper that runs but does not answer is not helped by this."},
		func(ctx context.Context, _ *helperStartInput) (*helperStartOutput, error) {
			service, ok := o.Accounts.(hostaccounts.UpdateService)
			if !ok || o.RestartPanel == nil {
				return nil, huma.Error503ServiceUnavailable("This panel cannot start the Panel helper: it does not run as the service the installer sets up. Start the helper on the server.")
			}
			read, cancel := context.WithTimeout(ctx, updateStatusWait)
			defer cancel()
			_, err := service.UpdateStatus(read)
			switch {
			case err == nil:
				return nil, huma.Error409Conflict("The Panel helper answers again, so nothing was restarted. Reload the page.")
			case brokerNotConfigured(read, o.Accounts):
				return nil, huma.Error503ServiceUnavailable(noAccountService)
			case !helperStartable(o):
				return nil, huma.Error409Conflict("The panel itself started less than two minutes ago, and the Panel helper with it, so nothing was restarted. Wait two minutes, then try again.")
			}
			o.RestartPanel()
			return &helperStartOutput{Body: HelperStart{Restarting: true}}, nil
		})
}

// notARelease says what a server that runs no release runs: a development
// build, or a build that does not say which version it is.
func notARelease(installed version.Info) string {
	if installed.Version == "unknown" {
		return "This server runs a Sifruno build that does not say which version it is"
	}
	return "This server runs a development build of Sifruno (" + installed.Version + ")"
}

// newer reports whether tag is newer than the installed Sifruno. A build
// that is no release is never older or newer than a tag Sifruno can tell
// offline, so no release is an update for it (see releaseInstallable).
func newer(tag string, installed version.Info) bool {
	if !installed.Release {
		return false
	}
	order, ok := version.Compare(tag, installed.Version)
	return ok && order > 0
}

// noAccountService is why a panel without the account service has no
// Update now; cannotUpdate is its answer to one.
const (
	noAccountService = "The panel does not run with the Panel helper here, so it cannot update the server or read an update's state."
	cannotUpdate     = "This panel cannot update the server: it does not run with the Panel helper here. Update from the command line as docs/installation.md describes (Update Sifruno)."
)

// brokerNotConfigured reports a panel started without --accounts-socket.
// The client answers that without asking anyone.
func brokerNotConfigured(ctx context.Context, service hostaccounts.Service) bool {
	c, err := service.Capability(ctx)
	return err == nil && c.Reason == "linux_broker_not_configured"
}

// updateRunning is the code of an Update now refused because an update
// already runs, so the page can follow that one; the other refusals with 409
// are about the release and keep the page where it is.
const updateRunning = "update_running"

func updatesReport(ctx context.Context, o Options, refresh bool) UpdatesReport {
	out := UpdatesReport{Installed: version.Current()}
	if o.Releases != nil {
		latest := o.Releases.Latest(ctx, refresh)
		out.Latest = &latest
		found := latest.State == updates.Found && latest.Installable
		out.UpdateAvailable = found && newer(latest.Tag, out.Installed)
		out.ReleaseInstallable = found && !out.Installed.Release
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
		// The page asks again by itself (web/src/Updates.tsx); a page of an
		// earlier release shows these words as they are.
		out.CanStartHelper = helperStartable(o)
		out.RunProblem = "The Panel helper did not answer, so the panel cannot tell whether an update is running. It may be restarting: reload the page in a minute."
	case status.State != "none":
		out.Run = &UpdateRun{State: status.State, Tag: status.Tag, StartedAt: status.StartedAt, FinishedAt: status.FinishedAt, ExitStatus: status.ExitStatus, Log: status.Log}
	}
	return out
}
