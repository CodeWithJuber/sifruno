package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// The third way to the old server's mailboxes on the card "Bring mailboxes
// from the old server": a full cPanel backup file of the account, for who has
// no login there any more. The panel streams it to the broker and keeps none
// of it. The broker keeps what belongs to the website's domain (its messages,
// the hashes of its passwords, its forwarders) for 24 hours at most, as a
// connection that the look, the mailboxes and the copy take like one to a
// server (internal/hostaccounts/mailfile.go).

// emailFileService is the broker client's side of it (client_mailmove.go).
type emailFileService interface {
	OpenMailFile(ctx context.Context, id string, in hostaccounts.MailFileInput, body io.Reader, actor string) (hostaccounts.Migration, error)
}

const emailFileAgain = "Choose the file again, then press Upload."

// emailFileError is emailMoveError for an upload, of which nothing is kept
// unless its code is stopped: then the broker's word on it is missing. A broker
// without the call hangs up on the body, and its 404 is often lost with it.
func emailFileError(err error, domain string) error {
	var failed *hostaccounts.MigrationError
	switch {
	case errors.As(err, &failed) && failed.Step == "space":
		return newMigrationProblem(http.StatusUnprocessableEntity, "This server does not have room for the mail in the backup file. "+failed.Detail, "Nothing of the file was kept. Free space on this server, then press Upload again.", "step space")
	case errors.Is(err, hostaccounts.ErrConflict) && !errors.Is(err, hostaccounts.ErrEmailOff) && !errors.Is(err, hostaccounts.ErrEmailNotHosted):
		return emailMoveProblem(http.StatusConflict, "", "The website was changed during the upload, or 16 connections to old servers are open on this server, the most there can be.", "Reload the page, then upload the file again. If that does not help, press Disconnect where a connection is not needed any more. One whose page is gone ends by itself after 24 hours.", err)
	case errors.Is(err, hostaccounts.ErrInvalid):
		return emailMoveProblem(http.StatusUnprocessableEntity, "", "The server refused the upload as it was sent.", emailMoveReload, err)
	case errors.As(err, &failed), errors.Is(err, hostaccounts.ErrNotFound), errors.Is(err, hostaccounts.ErrRecovery), errors.Is(err, hostaccounts.ErrEmailOff), errors.Is(err, hostaccounts.ErrEmailNotHosted):
		return emailMoveError(err, domain, false)
	}
	return emailMoveProblem(http.StatusServiceUnavailable, emailMoveStopped, "The account service on this server did not answer, so the panel cannot tell whether it took the file. One that is older than this panel can look like this too: restart it as root then (systemctl restart sifruno-broker).", "Check the sifruno-broker service on this server, then press Upload again. What it unpacked all the same is deleted after 24 hours.", err)
}

// registerWebsiteMailFile takes what the other routes of the move use.
func registerWebsiteMailFile(mux *routeMux, a huma.API, o Options,
	find func(ctx context.Context, id string, revision uint64, live bool) (hostaccounts.Account, emailMoveService, error)) {
	const path = emailRoute + "/move/file"
	upload := func(w http.ResponseWriter, r *http.Request) (_ hostaccounts.Migration, err error) {
		none := hostaccounts.Migration{}
		media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/octet-stream" || len(params) != 0 || r.ContentLength <= 0 || len(r.TransferEncoding) != 0 || r.URL.RawQuery != "" {
			return none, newMigrationProblem(http.StatusUnsupportedMediaType, "The backup file did not arrive as a file upload.", emailFileAgain, "")
		}
		if r.ContentLength > maxArchiveUpload {
			return none, newMigrationProblem(http.StatusRequestEntityTooLarge, "The backup file is larger than 32 GiB, the most one upload takes.", "Connect to the old server instead, with its WHM login or over SSH.", "")
		}
		extendDeadlines(w, archiveUploadWait)
		// The website's revision is the one it has now: what is read of the
		// file depends on its domain alone, and every later step names the
		// revision that the page shows.
		body := http.MaxBytesReader(w, r.Body, r.ContentLength)
		defer func() {
			if err != nil {
				// A browser that still sends hears the answer only once all
				// of the file is read.
				_, _ = io.Copy(io.Discard, body)
			}
		}()
		account, _, err := find(r.Context(), r.PathValue("account_id"), 0, false)
		if err != nil {
			return none, err
		}
		service, ok := o.Accounts.(emailFileService)
		if !ok {
			return none, emailMoveError(hostaccounts.ErrNotFound, account.Domain, false)
		}
		if account.State != "active" {
			return none, emailMoveProblem(http.StatusConflict, "", "This website is suspended or not set up yet, so no mailbox can be made here.", "Resume the website first, then upload the file.", nil)
		}
		ctx, cancel := context.WithTimeout(r.Context(), archiveUploadWait)
		defer cancel()
		m, err := service.OpenMailFile(ctx, account.ID, hostaccounts.MailFileInput{Size: r.ContentLength, ExpectedRevision: account.Revision}, body, siteActor(ctx))
		if err != nil {
			return none, emailFileError(err, account.Domain)
		}
		return m, nil
	}
	mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		m, err := upload(w, r)
		if err != nil {
			writeFileProblem(w, err)
			return
		}
		var out migrationSourceOutput
		out.Body.Source = migrationSource(m)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out.Body)
	})
	problem := map[string]*huma.MediaType{"application/problem+json": {Schema: &huma.Schema{Type: "object"}}}
	op := &huma.Operation{OperationID: "upload-website-mail-file", Method: http.MethodPost, Path: path, Summary: "Upload a cPanel backup file to bring its mailboxes",
		Description: "The body is the backup file's own bytes (application/octet-stream: cpmove-USER.tar.gz or backup-..._USER.tar.gz) with a Content-Length of at most 32 GiB. The file is not kept. The account service unpacks the mail, the passwords' hashes and the forwarders of the website's domain, root's only, for 24 hours or until the connection is cancelled; the answer is a migration source with via mail_file, whose id the look, the mailboxes and the copy take as migration. Nothing is made here by this. Admin session with Origin and CSRF; not an API token.",
		Parameters:  []*huma.Param{{Name: "account_id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}},
		RequestBody: &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}},
		Responses:   map[string]*huma.Response{"200": {Description: "The mail out of the backup file as a migration source.", Content: map[string]*huma.MediaType{"application/json": {Schema: &huma.Schema{Type: "object"}}}}}}
	for _, code := range []string{"403", "404", "409", "413", "415", "422", "503"} {
		op.Responses[code] = &huma.Response{Description: "A problem: what happened, why and what to do next.", Content: problem}
	}
	a.OpenAPI().AddOperation(op)
}
