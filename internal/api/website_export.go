package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// "Download as a cPanel backup" on a website's Backups page: the broker
// writes the site as cpmove-USER.tar.gz (hostaccounts README, Export), the
// page shows its progress, and the file comes over the panel's HTTPS once.
// A customer may export its own website: the file holds what its Files and
// Databases pages already give it. An API token may not: the file hands
// out the whole site, as the older backup downloads do.

const exportBase = "/api/v1/websites/sites/{account_id}/backups/export"

// SiteExport is a website's export as its Backups page shows it.
type SiteExport struct {
	State          string    `json:"state" enum:"none,running,ready,failed" doc:"none: no file; running: being made; ready: waiting for its download; failed: the last try did not finish (see problem)."`
	Step           string    `json:"step" doc:"While running: starting, databases or files."`
	Bytes          int64     `json:"bytes" doc:"While running, what is written so far; when ready, the file's size."`
	Name           string    `json:"name" doc:"The file's name, cpmove-USER.tar.gz."`
	Databases      []string  `json:"databases" doc:"The databases in the file."`
	Certificate    bool      `json:"certificate" doc:"The file holds the certificate and its private key."`
	HasCertificate bool      `json:"has_certificate" doc:"The website has a certificate the file can hold."`
	StartedAt      time.Time `json:"started_at,omitzero"`
	ExpiresAt      time.Time `json:"expires_at,omitzero" doc:"When the file is removed if nobody downloads it."`
	Problem        *Problem  `json:"problem,omitempty"`
}

// Problem is what went wrong and why, what to do next, and the account
// service's step and words for "Technical details". A website's customer
// reads message and next as well as an admin, so both are plain words, and
// a step only an admin can take is handed to "whoever runs this server",
// which the panel words as the customer's host. An admin's answer carries
// adminNext in its place: the step itself.
type Problem struct {
	Message string `json:"message" doc:"What happened and why, in plain words."`
	Next    string `json:"next,omitempty" doc:"What to do next, in plain words. A step only an admin can take is handed to whoever runs this server."`
	Step    string `json:"step,omitempty" doc:"The Panel helper's step that failed, for Technical details."`
	Detail  string `json:"detail,omitempty" doc:"The Panel helper's own words, for Technical details."`

	adminNext string // Next for an admin, where Next hands the step to another
}

// SiteExportBody starts an export.
type SiteExportBody struct {
	IncludeKey bool `json:"include_key" doc:"Put the website's certificate and its private key into the file, so the new host can serve HTTPS at once."`
}

type siteExportInput struct {
	AccountID string `path:"account_id"`
}
type siteExportStartInput struct {
	AccountID string `path:"account_id"`
	Body      SiteExportBody
}
type siteExportOutput struct{ Body SiteExport }

// What the export routes say. A website's customer reads them first as well
// as an admin, so each says what happened in plain words (GLOSSARY: a cPanel
// backup file, not an export); the part of the panel that answered and the
// admin's step go under Technical details.
const (
	exportNotSetUp  = "Making a cPanel backup file is not set up on this server, so the panel cannot show or make one."
	exportNoAnswer  = "The server did not answer, so the panel cannot show the cPanel backup file's state. Reload the page to try again."
	exportBusy      = "Another website's cPanel backup file is being made on this server, so this one did not start."
	exportRunning   = "This website's cPanel backup file is already being made. Wait for it to finish."
	exportNoFile    = "There is no finished file to download. It is removed after one complete download, or 24 hours after it was made. Make it again."
	exportNoDBList  = "The panel could not read this website's list of databases, so the cPanel backup file was not started. Try again in a minute; if it keeps failing, ask whoever runs this server to check that the database server is running."
	exportNoDBAdmin = "The panel could not read this website's list of databases, so the cPanel backup file was not started. Check that MariaDB is running under Server health (journalctl -u mariadb says why it stopped), then try again."
	exportUnread    = "The server could not read the file, so the download did not start. Try the download again."
	exportDatabase  = "One of this website's databases could not be read, so the cPanel backup file was not made."
	exportRefused   = "The server refused to make the file because a database it was given is not this website's, so there is no file."
	exportUnfinish  = "The server did not finish the cPanel backup file, so there is no file."
	exportFailed    = "The export did not finish."
	exportRunWait   = 2*time.Hour + 5*time.Minute // the broker allows two hours
	exportFileWait  = 2 * time.Hour
	exportDoneDelay = time.Minute
)

var exportNotSetUpNote = errors.New("the panel runs without the Panel helper's export operations or the database service, which a cPanel backup file needs")

// siteExports keeps, in the panel's memory, which websites' exports this
// panel started and how the last one ended; the broker keeps the file and
// the progress.
type siteExports struct {
	mu      sync.Mutex
	running map[string]time.Time
	failed  map[string]Problem
}

// What to do after a failed cPanel backup file, for both readers.
const (
	exportAgainLater  = "Make the file again in a few minutes."
	exportSeeWebsites = "Go back to Websites to see the websites as they are now."
	// For an admin, whose step it is.
	exportDatabaseAdmin = exportAgainLater + " If it keeps failing, check that MariaDB is running under Server health (journalctl -u mariadb says why it stopped)."
)

// exportProblem explains a broker answer: what happened and why, and what
// to do next, in plain words for both readers. The broker's own sentence,
// which may name the server's internals or a step only an admin can take,
// goes under Technical details with its step.
func exportProblem(err error) Problem {
	var failed *hostaccounts.BackupError
	switch {
	case errors.As(err, &failed):
		p := exportStepProblem(failed.Step, failed.Detail)
		p.Step, p.Detail = failed.Step, failed.Detail
		return p
	case errors.Is(err, hostaccounts.ErrConflict):
		return Problem{Message: exportBusy, Next: "Wait a few minutes for it to finish, then make the file again."}
	case errors.Is(err, hostaccounts.ErrBusy):
		return Problem{Message: websiteServerBusy, Next: exportAgainLater, Detail: "account service: " + err.Error()}
	case errors.Is(err, hostaccounts.ErrRecovery):
		return Problem{Message: websiteRecovery, Next: "Ask whoever runs this server to check the hosting account.", adminNext: "Check the hosting account under Hosting accounts; the service log says what stopped the last change (journalctl -u sifruno-broker).", Detail: websiteRecoveryNote.Error()}
	case errors.Is(err, hostaccounts.ErrNotFound):
		return Problem{Message: websiteNotFound, Next: exportSeeWebsites}
	case errors.Is(err, hostaccounts.ErrInvalid):
		return Problem{Message: exportRefused, Next: "Reload the page, then make the file again.", Detail: "account service: " + err.Error()}
	default:
		return Problem{Message: exportUnfinish, Next: exportAgainLater + " If it keeps failing, ask whoever runs this server to check the server.", adminNext: exportAgainLater + " If it keeps failing, check the service log (journalctl -u sifruno-broker).", Detail: "account service: " + err.Error()}
	}
}

// exportStepProblem is what a broker step's failure means for the file.
// human is a broker sentence written for a person, kept for Technical
// details: it names the database or the size that stopped the file.
func exportStepProblem(step, detail string) Problem {
	human := strings.HasPrefix(detail, "The ") || strings.HasPrefix(detail, "A ")
	const notMade = ", so the cPanel backup file was not made."
	switch step {
	case "database":
		if human {
			return Problem{Message: exportDatabase, Next: "Technical details say which database and why. Put that right, then make the file again; if you cannot, ask whoever runs this server.", adminNext: "Technical details say which database and why. Put that right, then make the file again; MariaDB's log may say more (journalctl -u mariadb)."}
		}
		return Problem{Message: exportDatabase, Next: exportAgainLater + " If it keeps failing, ask whoever runs this server to check the database server.", adminNext: exportDatabaseAdmin}
	case "dump":
		if human {
			return Problem{Message: "One of this website's databases is larger than the file can take" + notMade, Next: "Technical details say which database. Make it smaller, then make the file again."}
		}
		return Problem{Message: exportDatabase, Next: exportAgainLater + " If it keeps failing, ask whoever runs this server to check the database server.", adminNext: exportDatabaseAdmin}
	case "space":
		return Problem{Message: "There is not enough free disk space on this server to make the file" + notMade, Next: "Try again later. If it keeps failing, ask whoever runs this server to free up disk space.", adminNext: "Free up disk space on this server (Server health, Storage shows how full it is), then make the file again."}
	case "certificate":
		return Problem{Message: "The website's HTTPS certificate could not be read" + notMade, Next: "Make the file again without the certificate and its key; the new host makes a new certificate."}
	case "files":
		return Problem{Message: "The website's files could not all be read" + notMade, Next: exportAgainLater + " If it keeps failing, ask whoever runs this server to check the website's files.", adminNext: exportAgainLater + " If it keeps failing, Technical details say which step stopped, and the service log says why (journalctl -u sifruno-broker)."}
	case "size":
		return Problem{Message: "The website is larger than one cPanel backup file can take" + notMade, Next: "Make the website smaller, for example by removing old backups, caches and logs from its home folder, then make the file again."}
	case "time":
		return Problem{Message: "Making the file took longer than two hours, so it was stopped and there is no file.", Next: "Make the website smaller, then make the file again."}
	case "site":
		return Problem{Message: "This hosting account has no website yet, so there is nothing to put in a cPanel backup file.", Next: exportSeeWebsites}
	}
	return Problem{Message: "A step of making the file failed" + notMade, Next: exportAgainLater + " If it keeps failing, ask whoever runs this server to look at Technical details.", adminNext: exportAgainLater + " If it keeps failing, look at Technical details and the service log (journalctl -u sifruno-broker)."}
}

func exportStartError(err error) error {
	p := exportProblem(err)
	p.Message = strings.TrimSpace(p.Message + " " + p.Next)
	var technical []error
	if p.Step != "" {
		technical = append(technical, errors.New("step: "+p.Step))
	}
	if p.Detail != "" {
		technical = append(technical, errors.New(p.Detail))
	}
	switch {
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(p.Message, technical...)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(p.Message, technical...)
	default:
		return huma.Error503ServiceUnavailable(p.Message, technical...)
	}
}

// exportSite is the website in the address with its account and the broker's
// export service.
func exportSite(ctx context.Context, o Options, id string) (Website, hostaccounts.Account, hostaccounts.ExportService, error) {
	exports, ok := o.Accounts.(hostaccounts.ExportService)
	if !ok || o.Databases == nil {
		return Website{}, hostaccounts.Account{}, nil, huma.Error503ServiceUnavailable(exportNotSetUp, exportNotSetUpNote)
	}
	site, account, err := findWebsite(ctx, o, id)
	if err != nil {
		return Website{}, hostaccounts.Account{}, nil, err
	}
	if site.State == partlyDeleted {
		return Website{}, hostaccounts.Account{}, nil, huma.Error409Conflict(websitePartly)
	}
	return site, account, exports, nil
}

// view merges the broker's answer with what this panel remembers.
func (s *siteExports) view(account hostaccounts.Account, status hostaccounts.ExportStatus) SiteExport {
	out := SiteExport{State: status.State, Step: status.Step, Bytes: status.Bytes, Name: status.Name, Databases: status.Databases, Certificate: status.Certificate, HasCertificate: account.Certificate.Fingerprint != "", StartedAt: status.StartedAt, ExpiresAt: status.ExpiresAt}
	if out.Databases == nil {
		out.Databases = []string{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if status.State != hostaccounts.ExportNone {
		return out
	}
	if started, ok := s.running[account.ID]; ok {
		out.State, out.Step, out.StartedAt = hostaccounts.ExportRunning, "starting", started
		return out
	}
	if p, ok := s.failed[account.ID]; ok {
		out.State, out.Problem = "failed", &p
	}
	return out
}

// forViewer words the answer's next step for who reads it.
func forViewer(ctx context.Context, export SiteExport) SiteExport {
	if p := export.Problem; p != nil && p.adminNext != "" && mayNameOthers(ctx) {
		p.Next = p.adminNext
	}
	return export
}

// siteDatabaseNames are the site's databases as dbhost's registry records
// them, as a backup takes them.
func siteDatabaseNames(ctx context.Context, o Options, owner string) ([]string, error) {
	items, err := o.Databases.ListDatabases(ctx, owner)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, d := range items {
		if d.Owner == owner && strings.HasPrefix(d.Name, owner+"_") {
			names = append(names, d.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}

func registerSiteExport(mux *routeMux, a huma.API, o Options) {
	jobs := &siteExports{running: map[string]time.Time{}, failed: map[string]Problem{}}
	huma.Register(a, huma.Operation{OperationID: "get-website-export", Method: http.MethodGet, Path: exportBase, SkipValidateParams: true,
		Summary: "A website's cPanel backup file", Description: "Whether a cPanel-format backup file of the website is being made, is ready to download, or failed."}, func(ctx context.Context, in *siteExportInput) (*siteExportOutput, error) {
		_, account, exports, err := exportSite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		status, err := exports.ExportStatus(ctx, account.ID)
		if err != nil {
			return nil, huma.Error503ServiceUnavailable(exportNoAnswer, errors.New("account service: "+err.Error()))
		}
		return &siteExportOutput{Body: forViewer(ctx, jobs.view(account, status))}, nil
	})
	huma.Register(a, huma.Operation{OperationID: "export-website", Method: http.MethodPost, Path: exportBase, DefaultStatus: http.StatusAccepted, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary: "Make a website's cPanel backup file", Description: "Starts writing the website as cpmove-USER.tar.gz: its files, databases, scheduled jobs, domains and PHP version, and its certificate with the private key when include_key is true. Poll the export until it is ready, then download it."}, func(ctx context.Context, in *siteExportStartInput) (*siteExportOutput, error) {
		_, account, exports, err := exportSite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if account.State == "recovery_required" {
			return nil, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
		}
		status, err := exports.ExportStatus(ctx, account.ID)
		if err != nil {
			return nil, huma.Error503ServiceUnavailable(exportNoAnswer, errors.New("account service: "+err.Error()))
		}
		if status.State == hostaccounts.ExportRunning {
			return nil, huma.Error409Conflict(exportRunning)
		}
		dbs, err := siteDatabaseNames(ctx, o, account.Username)
		if err != nil {
			noList := exportNoDBList
			if mayNameOthers(ctx) {
				noList = exportNoDBAdmin
			}
			return nil, huma.Error503ServiceUnavailable(noList, errors.New("database registry: "+err.Error()))
		}
		jobs.mu.Lock()
		if _, busy := jobs.running[account.ID]; busy {
			jobs.mu.Unlock()
			return nil, huma.Error409Conflict(exportRunning)
		}
		started := time.Now().UTC()
		jobs.running[account.ID] = started
		delete(jobs.failed, account.ID)
		jobs.mu.Unlock()
		actor := siteActor(ctx)
		input := hostaccounts.ExportInput{Databases: dbs, IncludeKey: in.Body.IncludeKey, Reason: "Download as a cPanel backup"}
		go func() {
			work, cancel := context.WithTimeout(context.WithoutCancel(ctx), exportRunWait)
			defer cancel()
			_, err := exports.ExportAccount(work, account.ID, input, actor)
			jobs.mu.Lock()
			defer jobs.mu.Unlock()
			delete(jobs.running, account.ID)
			if err != nil {
				jobs.failed[account.ID] = exportProblem(err)
			}
		}()
		// The page asks again for the broker's progress.
		return &siteExportOutput{Body: forViewer(ctx, jobs.view(account, hostaccounts.ExportStatus{State: hostaccounts.ExportNone}))}, nil
	})
	mux.HandleFunc("GET "+exportBase+"/download", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if r.URL.RawQuery != "" {
			writeFileProblem(w, huma.Error422UnprocessableEntity("The download takes nothing in its address."))
			return
		}
		_, account, exports, err := exportSite(ctx, o, r.PathValue("account_id"))
		if err != nil {
			writeFileProblem(w, err)
			return
		}
		extendDeadlines(w, exportFileWait)
		ctx, cancel := context.WithTimeout(ctx, exportFileWait)
		defer cancel()
		status, body, err := exports.ExportFile(ctx, account.ID)
		if errors.Is(err, hostaccounts.ErrNotFound) {
			writeFileProblem(w, huma.Error404NotFound(exportNoFile))
			return
		}
		if err != nil {
			writeFileProblem(w, huma.Error503ServiceUnavailable(exportUnread, errors.New("account service: "+err.Error())))
			return
		}
		defer body.Close()
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": status.Name}))
		w.Header().Set("Content-Length", strconv.FormatInt(status.Bytes, 10))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		// The file goes once: after all of it has reached the browser's
		// connection it is removed. A download cut short keeps it for the
		// next try, until its 24 hours end.
		n, err := io.CopyN(w, body, status.Bytes)
		if err != nil || n != status.Bytes || http.NewResponseController(w).Flush() != nil {
			return
		}
		go func() {
			done, cancel := context.WithTimeout(context.Background(), exportDoneDelay)
			defer cancel()
			_, _ = exports.DeleteExport(done, account.ID, hostaccounts.ExportDeleteInput{Reason: "Downloaded through the panel"}, siteActor(ctx))
		}()
	})
	documentSiteExportDownload(a)
}

// documentSiteExportDownload describes the stream route in the API
// description, as the Huma routes are.
func documentSiteExportDownload(a huma.API) {
	id := &huma.Param{Name: "account_id", In: "path", Required: true, Schema: &huma.Schema{Type: "string", Pattern: websiteAccountForm}}
	problem := map[string]*huma.MediaType{"application/problem+json": {Schema: &huma.Schema{Type: "object"}}}
	op := &huma.Operation{OperationID: "download-website-export", Method: http.MethodGet, Path: exportBase + "/download", Summary: "Download a website's cPanel backup file", Description: "Streams the finished cpmove-USER.tar.gz as an attachment. After one complete download the file is removed. Admin or the website's own customer session; not an API token.", Parameters: []*huma.Param{id}, Responses: map[string]*huma.Response{}}
	for _, c := range []string{"403", "404", "409", "422", "503"} {
		op.Responses[c] = &huma.Response{Description: "A problem: what happened, why and what to do.", Content: problem}
	}
	op.Responses["200"] = &huma.Response{Description: "The file's bytes.", Content: map[string]*huma.MediaType{"application/gzip": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}
	a.OpenAPI().AddOperation(op)
}
