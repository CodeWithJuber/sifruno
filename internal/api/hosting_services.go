package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// The services the websites run on (docs/architecture.md, Services): an
// admin sees what each does, starts one of them again, and reads the end of
// its log. The Panel helper does it, over a fixed list of services
// (hostaccounts README, Services). Apart from /api/v1/services, the list of
// every unit the panel can read by itself, which API tokens may read too:
// these are for an admin's own session only. A customer's session is
// refused by the customer table, a token because the address is in no area
// of tokenAreas: a log names visitors, mailboxes and customers.

const hostingServicesPath = "/api/v1/hosting-services"

// hostingServiceReason is the reason in the Panel helper's own record of a
// restart asked for here.
const hostingServiceReason = "Restarted on the panel's Server health page"

const (
	// hostingServicesWait bounds a read, hostingServiceRestartWait a
	// restart: the Panel helper gives one three minutes.
	hostingServicesWait       = 30 * time.Second
	hostingServiceRestartWait = 4 * time.Minute
)

// HostingServicesReport is every service of the list this server has.
type HostingServicesReport struct {
	Items  []HostingServiceReport  `json:"items"`
	Recent []HostingServiceRestart `json:"recent" doc:"The last restarts asked for in the panel, newest first."`
}

// HostingServiceReport is one service as it is now.
type HostingServiceReport struct {
	ID      string    `json:"id" enum:"web,database,email,dns,cron,ssh,panel,helper"`
	Unit    string    `json:"unit" doc:"Its systemd unit, as systemd names it."`
	State   string    `json:"state" enum:"running,starting,stopping,stopped,failed"`
	Since   time.Time `json:"since,omitzero" doc:"When it was last started; not there when it does not run."`
	Restart bool      `json:"restart" doc:"The panel may start it again. SSH, the panel itself and the Panel helper are only looked at."`
}

// HostingServiceRestart is one restart. Result is "running" while it goes
// on or when its end is not recorded.
type HostingServiceRestart struct {
	Service string    `json:"service"`
	Result  string    `json:"result" enum:"running,restarted,failed"`
	At      time.Time `json:"at"`
}

// HostingServiceLog is the end of a service's log, oldest line first.
type HostingServiceLog struct {
	Service  string                  `json:"service"`
	Problems bool                    `json:"problems" doc:"Only lines that are a warning or an error."`
	More     bool                    `json:"more" doc:"The log has older lines than these."`
	Lines    []HostingServiceLogLine `json:"lines"`
}

type HostingServiceLogLine struct {
	At      time.Time `json:"at,omitzero"`
	Level   string    `json:"level,omitempty" enum:"error,warning"`
	Program string    `json:"program,omitempty" doc:"Who wrote it, where the log says."`
	Text    string    `json:"text"`
}

type hostingServicesOutput struct{ Body HostingServicesReport }
type hostingServiceLogOutput struct{ Body HostingServiceLog }
type hostingServiceLogInput struct {
	Service  string `path:"service" doc:"A service of the list, or server: the warnings and errors of every program on the server."`
	Problems bool   `query:"problems" doc:"Only warnings and errors; always so for server."`
}

// HostingServiceRestartBody is all a restart takes beside the service in
// the address.
type HostingServiceRestartBody struct {
	EvenIfBusy bool `json:"even_if_busy,omitempty" doc:"Restart although work that needs the service runs (409 service_busy), which then fails."`
}
type hostingServiceRestartInput struct {
	Service string `path:"service"`
	Body    HostingServiceRestartBody
}

var hostingServiceRestartPath = regexp.MustCompile(`^/api/v1/hosting-services/[a-z]{2,16}/restart$`)

func isHostingServicesPath(p string) bool {
	return p == hostingServicesPath || strings.HasPrefix(p, hostingServicesPath+"/")
}

func allowedHostingServicesMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && hostingServiceRestartPath.MatchString(r.URL.Path)
}

// hostingServiceNames say the job of each service in a sentence.
var hostingServiceNames = map[string]string{
	"web": "The web server", "database": "The database server", "email": "The mail server", "dns": "The name server",
	"cron": "The service for scheduled jobs", "ssh": "SSH", "panel": "The panel", "helper": "The Panel helper", "server": "The server",
}

// hostingServiceBusy says what runs, and what a restart would do to it.
var hostingServiceBusy = map[string]string{
	"backup":    "A backup or a restore is running, or a website is being copied, and it needs the databases",
	"website":   "A website is being made, restored or updated now, and it needs its database",
	"email":     "A change to a mailbox is being made now",
	"mail_copy": "Old mail is being copied into a mailbox now",
	"dns":       "A change to a domain's DNS is being made now",
}

const (
	hostingServicesOff    = "The panel does not run with the Panel helper here, so it cannot restart a service or show its log."
	hostingServicesSilent = "The Panel helper did not answer. Wait a minute, then try again. If it keeps failing, check the sifruno-broker service on the server."
	hostingServiceUnknown = "This server has no such service, so nothing was done. Reload the page to see the services it has."
)

// hostingServices is the Panel helper's side of this, or nil for a panel
// that runs without it.
func hostingServices(ctx context.Context, o Options) hostaccounts.HostServicesService {
	if o.Accounts == nil || brokerNotConfigured(ctx, o.Accounts) {
		return nil
	}
	service, _ := o.Accounts.(hostaccounts.HostServicesService)
	return service
}

func registerHostingServices(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-hosting-services", Method: http.MethodGet, Path: hostingServicesPath,
		Summary:     "The services the websites run on, and the last restarts",
		Description: "An admin's own session only (a customer's: 403; an API token: 403). Each service this server has of a fixed list: the web server, databases, email, DNS, scheduled jobs, SSH, the panel and the Panel helper."},
		func(ctx context.Context, _ *struct{}) (*hostingServicesOutput, error) {
			service := hostingServices(ctx, o)
			if service == nil {
				return nil, huma.Error503ServiceUnavailable(hostingServicesOff)
			}
			read, cancel := context.WithTimeout(ctx, hostingServicesWait)
			defer cancel()
			now, err := service.HostServices(read)
			if err != nil {
				return nil, huma.Error503ServiceUnavailable(hostingServicesSilent, technicalError(err))
			}
			return &hostingServicesOutput{Body: hostingServicesReport(now)}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "restart-hosting-service", Method: http.MethodPost, Path: hostingServicesPath + "/{service}/restart", MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Start one of the services again",
		Description: "An admin's own session, with Origin and the CSRF header. Answers once the service runs again, at most after three minutes. 409 service_busy names work that needs the service: even_if_busy: true restarts all the same, but not while Sifruno is being updated or another service restarts (409 without that code). 422 says what systemd said when it did not start. A web server whose settings have an error is not touched."},
		func(ctx context.Context, in *hostingServiceRestartInput) (*hostingServicesOutput, error) {
			service := hostingServices(ctx, o)
			if service == nil {
				return nil, huma.Error503ServiceUnavailable(hostingServicesOff)
			}
			// The second lock: the gate and the customer table already
			// refused anyone but an admin's own session.
			if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
				return nil, huma.Error403Forbidden("Only an admin of this server can restart a service, so nothing was done. Sign in as an admin, then try again.")
			}
			work, cancel := context.WithTimeout(ctx, hostingServiceRestartWait)
			defer cancel()
			now, err := service.RestartService(work, hostaccounts.RestartServiceInput{Service: in.Service, EvenIfBusy: in.Body.EvenIfBusy, Reason: hostingServiceReason}, siteActor(ctx))
			if err != nil {
				return nil, hostingServiceProblem(in.Service, err)
			}
			return &hostingServicesOutput{Body: hostingServicesReport(now)}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "get-hosting-service-log", Method: http.MethodGet, Path: hostingServicesPath + "/{service}/log", SkipValidateParams: true,
		Summary:     "The last lines of a service's log",
		Description: "An admin's own session only. At most 300 lines, oldest first, or with problems=true the last 300 warnings and errors. The service server answers those of every program on the server."},
		func(ctx context.Context, in *hostingServiceLogInput) (*hostingServiceLogOutput, error) {
			service := hostingServices(ctx, o)
			if service == nil {
				return nil, huma.Error503ServiceUnavailable(hostingServicesOff)
			}
			if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
				return nil, huma.Error403Forbidden("Only an admin of this server can read a service's log, so nothing was shown. Sign in as an admin, then try again.")
			}
			read, cancel := context.WithTimeout(ctx, hostingServicesWait)
			defer cancel()
			log, err := service.ServiceLog(read, in.Service, in.Problems || in.Service == "server")
			switch {
			case errors.Is(err, hostaccounts.ErrInvalid), errors.Is(err, hostaccounts.ErrNotFound):
				return nil, huma.Error404NotFound(hostingServiceUnknown)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable("The log could not be read: the Panel helper did not answer, or the log is not where this service writes it. Wait a minute, then try again. If it keeps failing, read the log on the server.", technicalError(err))
			}
			out := HostingServiceLog{Service: log.Service, Problems: log.Problems, More: log.More, Lines: make([]HostingServiceLogLine, len(log.Lines))}
			for i, line := range log.Lines {
				out.Lines[i] = HostingServiceLogLine(line)
			}
			return &hostingServiceLogOutput{Body: out}, nil
		})
}

// technicalError is what the Panel helper answered, for Technical details.
func technicalError(err error) error { return errors.New("account service: " + err.Error()) }

// hostingServiceProblem is a restart that was not made, or failed, in words.
func hostingServiceProblem(service string, err error) error {
	name := hostingServiceNames[service]
	var busy *hostaccounts.ServiceBusyError
	var failed *hostaccounts.ServiceRestartError
	switch {
	case errors.As(err, &busy) && busy.By == "update":
		return huma.Error409Conflict("Sifruno is being updated, and that restarts services itself, so nothing was done. Wait until the update is over, then try again.")
	case errors.As(err, &busy) && busy.By == "restart":
		return huma.Error409Conflict("Another service is being restarted, and one restarts at a time, so nothing was done. Try again in a minute.")
	case errors.As(err, &busy) && hostingServiceBusy[busy.By] != "":
		return &siteProblem{ErrorModel: huma.ErrorModel{Title: http.StatusText(http.StatusConflict), Status: http.StatusConflict,
			Detail: hostingServiceBusy[busy.By] + ", so nothing was restarted. Wait until it is over, or restart all the same: then that work fails and has to be done again."}, Code: "service_busy"}
	case errors.As(err, &failed) && failed.Step == "config":
		return huma.Error422UnprocessableEntity("The web server's settings have an error, so it was not restarted: it would have stopped and not started. Websites go on working as they were. Put the settings right on the server, then try again; Technical details has the error.", errors.New(failed.Detail))
	case errors.As(err, &failed) && failed.Step == "after":
		return huma.Error422UnprocessableEntity(name+" started, and stopped again within seconds. Its log says why: open it, put the cause right on the server, then try again.", errors.New(failed.Detail))
	case errors.As(err, &failed) && failed.Step == "kept":
		return huma.Error422UnprocessableEntity(name+" still runs with the process it had, so it was not restarted. It may hang. On the server, run the command under Technical details as root: it ends that process, and websites do not answer until it runs again. Then start it here.", errors.New(failed.Detail))
	case errors.As(err, &failed):
		return huma.Error422UnprocessableEntity(name+" did not start again, so what needs it does not work now. Its log says why: open it, put the cause right on the server, then try again.", errors.New(failed.Detail))
	case errors.Is(err, hostaccounts.ErrInvalid), errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(hostingServiceUnknown)
	}
	return huma.Error503ServiceUnavailable("The Panel helper did not answer, so the panel cannot tell whether the service was restarted. Reload this page in a minute to see what it does.", technicalError(err))
}

// hostingServicesReport puts the Panel helper's answer into the page's. Its
// record has two rows for a restart; the page shows the last of them.
func hostingServicesReport(now hostaccounts.HostServices) HostingServicesReport {
	out := HostingServicesReport{Items: make([]HostingServiceReport, len(now.Items)), Recent: []HostingServiceRestart{}}
	for i, item := range now.Items {
		out.Items[i] = HostingServiceReport(item)
	}
	seen := map[string]bool{}
	for i := len(now.Recent) - 1; i >= 0; i-- {
		row := now.Recent[i]
		if seen[row.OperationID] {
			continue
		}
		seen[row.OperationID] = true
		result := row.Status
		if result == "requested" {
			result = "running"
		}
		out.Recent = append(out.Recent, HostingServiceRestart{Service: row.Service, Result: result, At: row.RecordedAt})
	}
	return out
}
