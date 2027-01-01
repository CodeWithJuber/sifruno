package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/servers"
	"sifruno/internal/suspendnote"
	"sifruno/internal/wizard"
)

// Managing websites on another server, from the Servers page. An admin may
// save a second token for a server, with Websites only access there. With it
// this panel suspends and resumes a website there, makes a WordPress website,
// and follows its job. Who may ask is as for the list (serversAdmin). What is
// sent are the fixed requests of internal/servers, with values checked here
// and there: no path and no body goes through from the browser. A change is
// sent once. When its answer is lost, the answer here says that nobody knows,
// and the page looks again.

const (
	manageUnreadable  = "The tokens for managing websites on other servers could not be read: the file that keeps them is damaged, so nothing was changed. Move the file named under Technical details out of the way, then save those tokens again."
	manageUnwritable  = "The token could not be saved or removed: the panel could not write the file that keeps it. Nothing was changed. Check that this server has free disk space, then try again."
	manageNone        = "This panel has no token for managing websites on that server, so nothing was sent to it. Save one first: on the Servers page, open the server's menu and choose Manage websites there."
	manageOnGoing     = "The same change is being made on that server now, asked for from this panel, so it was not sent again. Wait until it is over."
	manageStale       = "This website changed on that server after the page read it, so nothing was sent. Look at it again, then decide."
	manageOtherDomain = "That website is not the one the page showed: that server has another domain under the same ID. Nothing was sent. Reload the page."
	manageRepair      = "This website needs a repair on that server first, so nothing was sent. Open that server's panel."
	manageState       = "The change must be to suspend the website or to resume it. Nothing was sent."
	manageNoRevision  = "The change did not say which state of the website it is for, so nothing was sent. Reload the page, then try again."

	// serverOutcomeUnknown is the code of a change whose end is not known.
	serverOutcomeUnknown = "outcome_unknown"
	// serverNotReached is the code when that server could not be asked.
	serverNotReached = "server_problem"
	// serverRefused is the code when that server said no.
	serverRefused = "server_refused"
)

// ServerManageBody is the second token of a server, as an admin enters it.
type ServerManageBody struct {
	Token            string  `json:"token" doc:"An API token made on that server with Websites only access."`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The list's revision."`
}

// ServerWebsite is a website of another server, as it is there now.
type ServerWebsite struct {
	ID       string `json:"id" doc:"Its hosting account's ID there."`
	Domain   string `json:"domain"`
	State    string `json:"state" doc:"active, suspended, recovery_required or partly_deleted."`
	Revision uint64 `json:"revision" doc:"Its revision there, which a change names as expected_revision."`
	Reason   string `json:"reason" doc:"The reason it was suspended with, or empty."`
	Warning  string `json:"warning,omitempty" doc:"After a change: what that server says is still to do, in its own words."`
}

// ServerWebsiteFound says whether that server has a website for a domain.
type ServerWebsiteFound struct {
	Website *ServerWebsite `json:"website,omitempty"`
}

// ServerWebsiteStateBody suspends or resumes a website there.
type ServerWebsiteStateBody struct {
	State            string `json:"state" enum:"active,suspended"`
	Domain           string `json:"domain" doc:"The website's domain, as the page shows it: another one under the same ID is refused."`
	Reason           string `json:"reason,omitempty" doc:"With suspended only: what the website's customer is shown. At most 200 letters on one line."`
	ExpectedRevision uint64 `json:"expected_revision" doc:"The website's revision there, as it was read."`
}

// ServerWebsiteBody is a new WordPress website to make there.
type ServerWebsiteBody struct {
	Domain        string `json:"domain"`
	Title         string `json:"title"`
	AdminUser     string `json:"admin_user"`
	AdminEmail    string `json:"admin_email"`
	AdminPassword string `json:"admin_password" format:"password" writeOnly:"true" doc:"Sent to that server in the one request. Never stored, noted or answered here."`
	PHPVersion    string `json:"php_version" enum:"8.1,8.2,8.3,8.4"`
}

// ServerJob is the making of a website there. Its words are that server's.
type ServerJob struct {
	ID        string            `json:"id"`
	Domain    string            `json:"domain"`
	State     string            `json:"state" enum:"running,succeeded,failed"`
	Steps     []ServerJobStep   `json:"steps"`
	Failure   *ServerJobFailure `json:"failure,omitempty"`
	WebsiteID string            `json:"website_id,omitempty" doc:"The finished website's ID there."`
	HTTPS     bool              `json:"https" doc:"The finished website has a certificate."`
}

type ServerJobStep struct {
	Title   string `json:"title"`
	State   string `json:"state" enum:"pending,running,done,skipped,failed,undone"`
	Message string `json:"message"`
}

type ServerJobFailure struct {
	What      string `json:"what"`
	Why       string `json:"why"`
	Next      string `json:"next"`
	Technical string `json:"technical"`
}

// ServerCreation is the website this panel last asked a server to make, until
// its end is known. It is kept in memory only.
type ServerCreation struct {
	Domain string    `json:"domain"`
	JobID  string    `json:"job_id,omitempty" doc:"Left out when that server's answer was lost: nobody here knows whether it makes the website."`
	At     time.Time `json:"at"`
}

type setServerManageInput struct {
	ID   string `path:"id"`
	Body ServerManageBody
}
type serverWebsiteInput struct {
	ID        string `path:"id"`
	WebsiteID string `path:"website_id"`
}
type serverWebsiteStateInput struct {
	ID        string `path:"id"`
	WebsiteID string `path:"website_id"`
	Body      ServerWebsiteStateBody
}
type findServerWebsiteInput struct {
	ID     string `path:"id"`
	Domain string `query:"domain" doc:"The website's main domain."`
}
type createServerWebsiteInput struct {
	ID   string `path:"id"`
	Body ServerWebsiteBody
}
type serverJobInput struct {
	ID    string `path:"id"`
	JobID string `path:"job_id"`
}
type serverWebsiteOutput struct{ Body ServerWebsite }
type serverWebsiteFoundOutput struct{ Body ServerWebsiteFound }
type serverJobOutput struct{ Body ServerJob }

var (
	serverStatePath  = regexp.MustCompile(`^/api/v1/servers/[^/]+/websites/[^/]+/state$`)
	serverCreatePath = regexp.MustCompile(`^/api/v1/servers/[^/]+/websites$`)
)

// serversAnswerWait is how long the panel may take to answer a request for
// the other servers: as long as they may, and a little more.
func serversAnswerWait(r *http.Request) time.Duration {
	const more = 15 * time.Second
	p := strings.TrimPrefix(r.URL.Path, serversPath+"/")
	switch {
	case r.Method == http.MethodPost && serverStatePath.MatchString(r.URL.Path):
		return servers.ReadWait + servers.StateWait + more
	case r.Method == http.MethodPost && serverCreatePath.MatchString(r.URL.Path):
		return servers.CreateWait + more
	case strings.Contains(p, "/websites") || strings.Contains(p, "/jobs/"):
		return servers.ReadWait + more
	}
	return servers.Wait + more
}

// creationKept is how long a website that was asked for is followed: that
// server gives its job far less.
const creationKept = time.Hour

// serverWork is what this panel is doing on the other servers now.
type serverWork struct {
	mu      sync.Mutex
	going   map[string]bool
	created map[string]ServerCreation // by the server's ID
}

// start claims a change, or says that the same one goes on.
func (w *serverWork) start(key string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.going[key] {
		return false
	}
	if w.going == nil {
		w.going = map[string]bool{}
	}
	w.going[key] = true
	return true
}

func (w *serverWork) end(key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.going, key)
}

func (w *serverWork) follow(server string, c ServerCreation) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.created == nil {
		w.created = map[string]ServerCreation{}
	}
	w.created[server] = c
}

// over forgets a website that was asked for, by its job or its domain.
func (w *serverWork) over(server, jobID, domain string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c, ok := w.created[server]; ok && (jobID != "" && c.JobID == jobID || domain != "" && c.JobID == "" && c.Domain == domain) {
		delete(w.created, server)
	}
}

func (w *serverWork) creation(server string) *ServerCreation {
	w.mu.Lock()
	defer w.mu.Unlock()
	c, ok := w.created[server]
	if !ok || time.Since(c.At) > creationKept {
		delete(w.created, server)
		return nil
	}
	return &c
}

func serverWebsite(s *servers.Site, warning string) ServerWebsite {
	return ServerWebsite{ID: s.ID, Domain: s.Domain, State: s.State, Revision: s.Revision, Reason: s.Reason, Warning: warning}
}

func serverJob(j *servers.Job) ServerJob {
	out := ServerJob{ID: j.ID, Domain: j.Domain, State: j.State, Steps: make([]ServerJobStep, len(j.Steps)), WebsiteID: j.Made, HTTPS: j.HTTPS}
	for i, step := range j.Steps {
		out.Steps[i] = ServerJobStep(step)
	}
	if f := j.Failure; f != nil {
		out.Failure = (*ServerJobFailure)(f)
	}
	return out
}

// manageProblem words what another server did not do. done is the change in a
// sentence, such as "example.com was suspended", or "" for a read.
func manageProblem(r *servers.Refusal, done string) error {
	status, code, detail := http.StatusServiceUnavailable, serverNotReached, r.What+"."
	switch {
	case r.Unknown:
		code = serverOutcomeUnknown
		detail = "It is not known whether " + done + ": that server got the request, and its answer did not arrive. It was not sent again, and it may still finish there. Look at the website there before you try again."
	case r.Kind == "refused":
		status, code = http.StatusConflict, serverRefused
		if r.Field != "" {
			status = http.StatusUnprocessableEntity
		}
		detail = strings.TrimSpace("That server refused it, so nothing was changed there. " + r.Why + " " + r.Next)
	case r.Missing:
		status, code = http.StatusNotFound, serverRefused
		detail = r.What + ", so nothing was changed. " + r.Why + " " + r.Next
	case done != "":
		detail = r.What + ", so nothing was changed there. " + r.Why + " " + r.Next
	default:
		detail = r.What + ". " + r.Why + " " + r.Next
	}
	out := &siteProblem{ErrorModel: huma.ErrorModel{Title: http.StatusText(status), Status: status, Detail: detail}, Code: code}
	at := &huma.ErrorDetail{Message: "other server: " + r.Technical}
	if r.Field != "" {
		at.Location = "body." + r.Field
	}
	out.Errors = []*huma.ErrorDetail{at}
	return out
}

// noteServer names the other server in the record of changes: its host, which
// the record keeps, and never the token.
func noteServer(ctx context.Context, m servers.Managed) { noteActivityID(ctx, "server", m.Host()) }

func registerServersManage(a huma.API, o Options, client *servers.Client, cache *serverCache, work *serverWork, changed func(context.Context, *uint64, func(uint64) (servers.Saved, error)) (*serverListOutput, error)) {
	managed := func(ctx context.Context, id string) (servers.Managed, error) {
		if err := serversAdmin(ctx, o); err != nil {
			return servers.Managed{}, err
		}
		m, err := o.Servers.Managed(id)
		if err != nil {
			return m, serversError(o, err)
		}
		noteServer(ctx, m)
		return m, nil
	}
	const who = "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). "
	post := func(id, path, summary, description string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodPost, Path: path, MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true, Summary: summary, Description: who + "With Origin and the CSRF header. " + description}
	}
	get := func(id, path, summary, description string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodGet, Path: path, SkipValidateParams: true, Summary: summary, Description: who + description}
	}

	huma.Register(a, post("set-server-manage", serversPath+"/{id}/manage", "Let this panel manage websites on a saved server",
		"Takes token and expected_revision, the list's. That server is asked once what access the token has: only Websites only is taken, and nothing changes there. The token is never answered again."),
		func(ctx context.Context, in *setServerManageInput) (*serverListOutput, error) {
			return changed(ctx, in.Body.ExpectedRevision, func(revision uint64) (servers.Saved, error) {
				m, err := o.Servers.CheckManage(in.ID, in.Body.Token, revision)
				if err != nil {
					return servers.Saved{}, err
				}
				noteServer(ctx, m)
				if refused := client.CheckToken(ctx, m); refused != nil {
					return servers.Saved{}, &refusedToken{refused}
				}
				if err := o.Servers.SetManage(in.ID, in.Body.Token, revision); err != nil {
					return servers.Saved{}, manageWrite(err)
				}
				return o.Servers.Read()
			})
		})

	huma.Register(a, post("remove-server-manage", serversPath+"/{id}/manage/remove", "Stop managing websites on a saved server",
		"Takes expected_revision, the list's. Forgets the second token; it still exists on that server until it is revoked there."),
		func(ctx context.Context, in *removeServerInput) (*serverListOutput, error) {
			return changed(ctx, in.Body.ExpectedRevision, func(revision uint64) (servers.Saved, error) {
				if m, err := o.Servers.Managed(in.ID); err == nil {
					noteServer(ctx, m)
				}
				if err := o.Servers.RemoveManage(in.ID, revision); err != nil {
					return servers.Saved{}, manageWrite(err)
				}
				return o.Servers.Read()
			})
		})

	huma.Register(a, get("get-server-website", serversPath+"/{id}/websites/{website_id}", "One website of another server, as it is there now",
		"Asks that server with the second token, waiting at most 30 seconds."),
		func(ctx context.Context, in *serverWebsiteInput) (*serverWebsiteOutput, error) {
			m, err := managed(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			site, refused := client.ReadSite(ctx, m, in.WebsiteID)
			if refused != nil {
				return nil, manageProblem(refused, "")
			}
			return &serverWebsiteOutput{Body: serverWebsite(site, "")}, nil
		})

	huma.Register(a, get("find-server-website", serversPath+"/{id}/websites", "Whether another server has a website for a domain",
		"For a new website whose answer was lost. Asks that server with the second token, waiting at most 30 seconds. No website: website is left out, and that server may still be making it."),
		func(ctx context.Context, in *findServerWebsiteInput) (*serverWebsiteFoundOutput, error) {
			m, err := managed(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			site, refused := client.FindSite(ctx, m, in.Domain)
			if refused != nil {
				return nil, manageProblem(refused, "")
			}
			out := &serverWebsiteFoundOutput{}
			if site != nil {
				found := serverWebsite(site, "")
				out.Body.Website = &found
				work.over(m.ID, "", site.Domain)
				cache.forget(m.ID)
			}
			return out, nil
		})

	huma.Register(a, post("set-server-website-state", serversPath+"/{id}/websites/{website_id}/state", "Suspend or resume a website on another server",
		"Takes state, domain, reason and expected_revision, the website's there. The website is read there first; the change is then sent once. 503 server_problem: that server could not be asked, and nothing changed. 409 server_refused: it said no. 503 outcome_unknown: the change was sent and its answer did not arrive, so read the website again; nothing is sent twice. It may take 11 minutes."),
		func(ctx context.Context, in *serverWebsiteStateInput) (*serverWebsiteOutput, error) {
			m, err := managed(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			state, reason := in.Body.State, ""
			switch state {
			case "active":
				if in.Body.Reason != "" {
					return nil, huma.Error422UnprocessableEntity(websiteReasonOnResume)
				}
			case "suspended":
				if reason, err = suspendnote.CleanReason(in.Body.Reason); err != nil {
					return nil, huma.Error422UnprocessableEntity(err.Error())
				}
			default:
				return nil, huma.Error422UnprocessableEntity(manageState)
			}
			noteActivityVariant(ctx, state)
			if in.Body.ExpectedRevision == 0 {
				return nil, huma.Error422UnprocessableEntity(manageNoRevision)
			}
			key := m.ID + "/" + in.WebsiteID
			if !work.start(key) {
				return nil, huma.Error409Conflict(manageOnGoing)
			}
			defer work.end(key)
			done := " was suspended"
			if state == "active" {
				done = " was resumed"
			}
			now, refused := client.ReadSite(ctx, m, in.WebsiteID)
			if refused != nil {
				return nil, manageProblem(refused, "it"+done)
			}
			if now.Domain != in.Body.Domain {
				return nil, huma.Error409Conflict(manageOtherDomain)
			}
			noteActivityID(ctx, "server_domain", now.Domain)
			switch {
			case now.State != "active" && now.State != "suspended":
				return nil, huma.Error409Conflict(manageRepair)
			case now.State == state:
				return nil, huma.Error409Conflict("That server already has this website as " + state + ", so nothing was sent. Reload the page.")
			case now.Revision != in.Body.ExpectedRevision:
				return nil, huma.Error409Conflict(manageStale)
			}
			// From here on a closed page must not cut the change off.
			site, warning, refused := client.SetSiteState(context.WithoutCancel(ctx), m, in.WebsiteID, state, reason, now.Revision)
			cache.forget(m.ID)
			if refused != nil {
				if refused.Unknown {
					noteActivityVariant(ctx, state+"-unknown")
				}
				return nil, manageProblem(refused, now.Domain+done)
			}
			return &serverWebsiteOutput{Body: serverWebsite(site, warning)}, nil
		})

	huma.Register(a, post("create-server-website", serversPath+"/{id}/websites", "Make a WordPress website on another server",
		"Takes domain, title, admin_user, admin_email, admin_password and php_version; the disk limit is that server's default and no plan is set. Sent once. Answers the job there, to be read at .../jobs/{job_id}. 503 outcome_unknown: the answer did not arrive, so look for the domain there; that server refuses a domain it has or is making."),
		func(ctx context.Context, in *createServerWebsiteInput) (*serverJobOutput, error) {
			defer func() { in.Body.AdminPassword = "" }()
			m, err := managed(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			b := in.Body
			w, err := wizard.Validate(wizard.Input{Domain: b.Domain, Title: b.Title, AdminUser: b.AdminUser, AdminEmail: b.AdminEmail, AdminPassword: b.AdminPassword, PHPVersion: b.PHPVersion})
			if err != nil {
				return nil, wizardError(err)
			}
			noteActivityID(ctx, "server_domain", w.Domain)
			key := m.ID + "//" + w.Domain
			if !work.start(key) {
				return nil, huma.Error409Conflict(manageOnGoing)
			}
			defer work.end(key)
			job, refused := client.CreateWordPress(context.WithoutCancel(ctx), m, servers.NewWordPress{Domain: w.Domain, Title: w.Title, AdminUser: w.AdminUser, AdminEmail: w.AdminEmail, Password: w.AdminPassword, PHPVersion: w.PHPVersion})
			if refused != nil {
				if refused.Unknown {
					noteActivityVariant(ctx, "unknown")
					work.follow(m.ID, ServerCreation{Domain: w.Domain, At: time.Now().UTC()})
				}
				return nil, manageProblem(refused, "the website "+w.Domain+" is being made")
			}
			work.follow(m.ID, ServerCreation{Domain: job.Domain, JobID: job.ID, At: time.Now().UTC()})
			return &serverJobOutput{Body: serverJob(job)}, nil
		})

	huma.Register(a, get("get-server-job", serversPath+"/{id}/jobs/{job_id}", "How far another server is with a new website",
		"Asks that server with the second token, waiting at most 30 seconds."),
		func(ctx context.Context, in *serverJobInput) (*serverJobOutput, error) {
			m, err := managed(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			job, refused := client.ReadJob(ctx, m, in.JobID)
			if refused != nil {
				if refused.Missing {
					work.over(m.ID, in.JobID, "")
				}
				return nil, manageProblem(refused, "")
			}
			if job.State != wizard.StateRunning {
				work.over(m.ID, job.ID, "")
				cache.forget(m.ID)
			}
			return &serverJobOutput{Body: serverJob(job)}, nil
		})
}

// refusedToken is a second token that was not saved, because of what its
// server says of it.
type refusedToken struct{ *servers.Refusal }

func (e *refusedToken) Error() string { return "servers: the token was not taken: " + e.Kind }

// manageWrite tells a failed write of the second tokens from one of the list.
func manageWrite(err error) error {
	var field *servers.FieldError
	if errors.As(err, &field) {
		return err
	}
	for _, known := range []error{servers.ErrStale, servers.ErrMissing, servers.ErrUnreadable, servers.ErrManageUnreadable} {
		if errors.Is(err, known) {
			return err
		}
	}
	return errManageUnwritable
}

var errManageUnwritable = errors.New("servers: the token could not be written")
