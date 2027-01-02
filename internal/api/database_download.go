package api

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// "Download" on a website's Databases page: one database as SQL, compressed,
// straight from the database server to the browser. No file of it is kept on
// the server.
//
// It takes two requests. The POST checks what can be checked, so a refusal
// reaches the page with its reason, and it is the entry in Activity. It
// answers an address with a code that works once, for a minute, for the login
// that asked. The GET at that address is an ordinary browser download.

// databaseDownloader is the part of dbhost a download uses. A database
// service without it makes no downloads.
type databaseDownloader interface {
	BrokenViews(ctx context.Context, owner, name string) ([]string, error)
	DumpDatabase(ctx context.Context, owner, name string, w io.Writer) error
}

const (
	databaseDownloadWait = 2 * time.Hour
	// A browser that takes nothing for this long has gone.
	databaseDownloadStall = time.Minute
	databaseDownloadCode  = time.Minute
	databaseDownloadsMost = 3
	databaseCodesMost     = 200

	databaseDownloadRunning = "A database of this website is being downloaded already. Wait until your browser has finished it, or stop it there, then try again."
	databaseDownloadsBusy   = "Three databases are being downloaded from this server already, the most at one time. Try again in a few minutes."
	databaseDownloadOver    = "This download link has been used or is older than a minute. Go back to Databases and press Download again."
	databaseDownloadEnded   = "Your panel login was changed or lost this website meanwhile, so the download did not start. Reload the page."
	databaseDownloadFailed  = "The database server could not write out this database, so the download did not start. Open Technical details to see why."
)

type siteDatabaseDownloadInput struct {
	AccountID string `path:"account_id"`
	Name      string `path:"name"`
	Body      struct{}
}
type siteDatabaseDownloadBody struct {
	URL       string    `json:"url" doc:"Where the browser gets the file, on the panel's own address. It works once, for the login that asked."`
	ExpiresAt time.Time `json:"expires_at" doc:"When the address stops working if it was not used."`
	LeftOut   []string  `json:"left_out" doc:"Views the database server itself cannot read, so the file does not have them."`
}
type siteDatabaseDownloadOutput struct{ Body siteDatabaseDownloadBody }

// databaseDownloads holds the codes not used yet and the downloads that run.
// Both are in the panel's memory: a restart ends them.
type databaseDownloads struct {
	mu      sync.Mutex
	codes   map[string]databaseTicket
	running map[string]bool // by website
}

type databaseTicket struct {
	account, name, login string
	expires              time.Time
}

// full says why no download can start for the website now, or "".
func (d *databaseDownloads) full(account string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.fullLocked(account)
}

func (d *databaseDownloads) fullLocked(account string) string {
	switch {
	case d.running[account]:
		return databaseDownloadRunning
	case len(d.running) >= databaseDownloadsMost:
		return databaseDownloadsBusy
	}
	return ""
}

func (d *databaseDownloads) ticket(t databaseTicket, now time.Time) (string, bool) {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for code, old := range d.codes {
		if !now.Before(old.expires) || old.account == t.account && old.login == t.login {
			delete(d.codes, code)
		}
	}
	if len(d.codes) >= databaseCodesMost {
		return "", false
	}
	if d.codes == nil {
		d.codes = map[string]databaseTicket{}
	}
	code := base64.RawURLEncoding.EncodeToString(b[:])
	d.codes[code] = t
	return code, true
}

// begin uses the code up and takes the website's place, in one step. busy is
// why there is no place; then the code stays for another try. end gives the
// place back.
func (d *databaseDownloads) begin(code string, want databaseTicket, now time.Time) (end func(), busy string, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, found := d.codes[code]
	if !found || t.account != want.account || t.name != want.name || t.login != want.login || !now.Before(t.expires) {
		return nil, "", false
	}
	if busy = d.fullLocked(want.account); busy != "" {
		return nil, busy, true
	}
	delete(d.codes, code)
	if d.running == nil {
		d.running = map[string]bool{}
	}
	d.running[want.account] = true
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.running, want.account)
	}, "", true
}

var databaseCodeForm = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

func registerSiteDatabaseDownload(mux *routeMux, a huma.API, o Options) {
	const path = "/api/v1/websites/sites/{account_id}/databases/{name}/download"
	downloads := &databaseDownloads{}
	// find answers the database service for one of the website's own
	// databases.
	find := func(ctx context.Context, accountID, name string) (databaseDownloader, string, error) {
		owner, err := siteDatabaseOwner(ctx, o, accountID)
		if err != nil {
			return nil, "", err
		}
		service, ok := o.Databases.(databaseDownloader)
		if !ok {
			return nil, "", huma.Error503ServiceUnavailable(databasesNotSetUp, errors.New("the database service makes no downloads"))
		}
		return service, owner, ownsDatabase(ctx, o.Databases, owner, name)
	}
	huma.Register(a, huma.Operation{OperationID: "start-site-database-download", Method: http.MethodPost, Path: path, DefaultStatus: http.StatusCreated,
		Summary: "Get the address to download one database from", MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
	}, func(ctx context.Context, in *siteDatabaseDownloadInput) (*siteDatabaseDownloadOutput, error) {
		ctx, cancel := context.WithTimeout(ctx, databaseWait)
		defer cancel()
		service, owner, err := find(ctx, in.AccountID, in.Name)
		if err != nil {
			return nil, err
		}
		principal, admitted := requestPrincipal(ctx)
		if !admitted {
			return nil, huma.Error403Forbidden(databaseDownloadEnded)
		}
		if why := downloads.full(in.AccountID); why != "" {
			return nil, huma.Error429TooManyRequests(why)
		}
		views, err := service.BrokenViews(ctx, owner, in.Name)
		if err != nil {
			return nil, databaseFailure(ctx, err)
		}
		now := time.Now()
		t := databaseTicket{account: in.AccountID, name: in.Name, login: principal.SignedInAs(), expires: now.Add(databaseDownloadCode)}
		code, ok := downloads.ticket(t, now)
		if !ok {
			return nil, huma.Error429TooManyRequests(databaseDownloadsBusy)
		}
		noteActivityID(ctx, "name", in.Name)
		return &siteDatabaseDownloadOutput{Body: siteDatabaseDownloadBody{
			URL:       "/api/v1/websites/sites/" + in.AccountID + "/databases/" + in.Name + "/download?code=" + code,
			ExpiresAt: t.expires.UTC(), LeftOut: append([]string{}, views...),
		}}, nil
	})
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		code, one := strings.CutPrefix(r.URL.RawQuery, "code=")
		if !one || !databaseCodeForm.MatchString(code) {
			writeFileProblem(w, huma.Error422UnprocessableEntity("The download needs the code from its link in the address, and nothing else."))
			return
		}
		accountID, name := r.PathValue("account_id"), r.PathValue("name")
		service, owner, err := find(ctx, accountID, name)
		if err != nil {
			writeFileProblem(w, err)
			return
		}
		principal, admitted := requestPrincipal(ctx)
		if !admitted {
			writeFileProblem(w, huma.Error403Forbidden(databaseDownloadEnded))
			return
		}
		now := time.Now()
		end, busy, ok := downloads.begin(code, databaseTicket{account: accountID, name: name, login: principal.SignedInAs()}, now)
		switch {
		case !ok:
			writeFileProblem(w, huma.Error404NotFound(databaseDownloadOver))
			return
		case busy != "":
			writeFileProblem(w, huma.Error429TooManyRequests(busy))
			return
		}
		defer end()
		extendDeadlines(w, databaseDownloadWait)
		ctx, cancel := context.WithTimeout(ctx, databaseDownloadWait)
		defer cancel()
		// The answer starts with the dump's first bytes, so a server that
		// writes none still gets to say why.
		out := &databaseDownloadWriter{w: w, name: name + "-" + now.UTC().Format("2006-01-02") + ".sql.gz"}
		buffered := bufio.NewWriterSize(out, 64<<10)
		packed, _ := gzip.NewWriterLevel(buffered, gzip.BestSpeed)
		if err = service.DumpDatabase(ctx, owner, name, packed); err == nil {
			if err = errors.Join(packed.Close(), buffered.Flush()); err == nil {
				return
			}
		}
		if r.Context().Err() == nil {
			log.Printf("database downloads: %s of account %s did not finish: %s", name, accountID, scrubDatabaseText(err.Error()))
		}
		if !out.started {
			writeFileProblem(w, databaseFailureWith(ctx, databaseDownloadFailed, err))
			return
		}
		// Part of the file is with the browser. Breaking the connection
		// makes it report a failed download instead of keeping half a
		// database as a whole one.
		panic(http.ErrAbortHandler)
	})
	documentSiteDatabaseDownload(a, path)
}

// databaseDownloadWriter sends the file's headers with its first bytes, and
// gives the browser databaseDownloadStall for each piece.
type databaseDownloadWriter struct {
	w       http.ResponseWriter
	name    string
	started bool
}

func (d *databaseDownloadWriter) Write(p []byte) (int, error) {
	if !d.started {
		d.started = true
		h := d.w.Header()
		h.Set("Content-Type", "application/gzip")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.name}))
		h.Set("Cache-Control", "no-store")
		d.w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(d.w).SetWriteDeadline(time.Now().Add(databaseDownloadStall))
	return d.w.Write(p)
}

// documentSiteDatabaseDownload describes the stream route in the API
// description, as the Huma routes are.
func documentSiteDatabaseDownload(a huma.API, path string) {
	text := func(name, in, form string) *huma.Param {
		return &huma.Param{Name: name, In: in, Required: true, Schema: &huma.Schema{Type: "string", Pattern: form}}
	}
	problem := map[string]*huma.MediaType{"application/problem+json": {Schema: &huma.Schema{Type: "object"}}}
	op := &huma.Operation{OperationID: "download-site-database", Method: http.MethodGet, Path: path, Summary: "Download one database as compressed SQL",
		Description: "Streams the database as an attachment, NAME-DATE.sql.gz. The code comes from start-site-database-download and works once. Admin or the website's own customer session; not an API token.",
		Parameters:  []*huma.Param{text("account_id", "path", websiteAccountForm), text("name", "path", "^[A-Za-z0-9_]{1,64}$"), text("code", "query", databaseCodeForm.String())},
		Responses:   map[string]*huma.Response{}}
	for _, c := range []string{"403", "404", "422", "429", "502", "503"} {
		op.Responses[c] = &huma.Response{Description: "A problem: what happened, why and what to do.", Content: problem}
	}
	op.Responses["200"] = &huma.Response{Description: "The file's bytes.", Content: map[string]*huma.MediaType{"application/gzip": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}
	a.OpenAPI().AddOperation(op)
}
