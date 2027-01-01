package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitebackups"
	"sifruno/internal/wizard"
)

// Putting a test copy live (internal/sitebackups/put_live.go). The address
// names the live website, which is the one that changes: who may restore it may
// do this, when the copy is the login's too. The panel's own record says which
// website is the copy of which.

// WebsitePutLiveBody is a request to put a test copy live.
type WebsitePutLiveBody struct {
	CopyAccountID        string `json:"copy_account_id" doc:"The test copy's hosting account. It must be a test copy of the website in the address."`
	What                 string `json:"what" enum:"both,files" doc:"both: the files and the database. files: the files without the uploads; the live website keeps its database and uploads."`
	ConfirmDomain        string `json:"confirm_domain" maxLength:"253" doc:"The live website's domain, typed by the person to confirm."`
	ExpectedRevision     uint64 `json:"expected_revision" doc:"The revision the live website's entry had."`
	ExpectedCopyRevision uint64 `json:"expected_copy_revision" doc:"The revision the test copy's entry had."`
}

// WebsitePutLive is what a website's page shows of it.
type WebsitePutLive struct {
	Configured bool                    `json:"configured" doc:"Backup storage is set up. Without it no test copy can go live, because there would be no way back."`
	Running    *sitebackups.LiveJob    `json:"running" doc:"The test copy that is being put live over this website now, or null."`
	Last       *sitebackups.LiveResult `json:"last" doc:"How the last one ended, or null."`
}
type websitePutLiveInput struct {
	AccountID string `path:"account_id"`
	Body      WebsitePutLiveBody
}
type websitePutLiveStarted struct {
	Running sitebackups.LiveJob `json:"running"`
}
type websitePutLiveStartedOutput struct{ Body websitePutLiveStarted }
type websitePutLiveOutput struct{ Body WebsitePutLive }

const (
	putLiveKind       = "Only a WordPress website's test copy can be put live, so nothing was started."
	putLiveNoPair     = "That website is not a test copy of this one, so it was not put live. Reload the page to see the test copies there are."
	putLiveWhat       = "what must be both or files."
	putLiveCopyStale  = "The test copy changed after the page loaded it, so nothing was started. Reload the page, check the copy, then try again."
	putLiveNoStorage  = "Backup storage is not set up, so the copy was not put live: without a backup there is no way back. Set it up under Backups, Backup storage, then try again."
	putLiveNoneYet    = "Backups are not set up on this server, so the copy was not put live: without a backup there is no way back. Ask whoever runs this server to set them up."
	putLiveBusy       = "This website already has a backup, restore or other job running, so the copy was not put live. Wait for it to finish, then try again."
	putLiveCopyBusy   = "The test copy has a backup, restore or other job running, so it was not put live. Wait for it to finish, then try again."
	putLiveClosed     = "This website could not be put back after an earlier test copy, and may still be closed to visitors. Restore one of its backups with the files first, on its Backups page. Then try again."
	putLiveOld        = "The Panel helper cannot put a test copy live, so nothing was started. It is older than the panel: run the installer again."
	putLiveNotSaved   = "The panel could not save what it was about to do, so nothing was started. The server's disk may be full. Make room on it, then try again."
	putLiveNotStarted = "The panel could not read whether backups are set up, so nothing was started. Try again in a minute."
)

// putLiveState refuses a website that is not whole and live. Everyone is
// refused, an admin too: nothing of a suspended website runs.
func putLiveState(site Website, a hostaccounts.Account) error {
	switch {
	case site.State == partlyDeleted:
		return huma.Error409Conflict(websitePartly)
	case a.State == "recovery_required":
		return huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
	case a.State == "suspended":
		return huma.Error409Conflict(site.Domain + " is suspended, so the copy was not put live. Try again once it is resumed.")
	case a.State != "active":
		return huma.Error409Conflict(site.Domain + " is not live, so the copy was not put live. Reload the page to see how it is now.")
	case site.Kind != wizard.KindWordPress:
		return huma.Error409Conflict(putLiveKind)
	}
	return nil
}

func registerWebsitePutLive(a huma.API, o Options) {
	const path = "/api/v1/websites/sites/{account_id}/put-live"
	huma.Register(a, huma.Operation{OperationID: "get-website-put-live", Method: http.MethodGet, Path: path, SkipValidateParams: true,
		Summary: "Read how putting a test copy live goes", Description: "The test copy that is being put live over this website, how far it is, and how the last one ended."},
		func(ctx context.Context, in *websiteBackupsInput) (*websitePutLiveOutput, error) {
			_, account, err := backupSite(ctx, o, in.AccountID)
			if err != nil {
				return nil, err
			}
			live := o.Backups.Live(account.ID)
			status, err := o.Backups.Status(ctx)
			// A job that runs is shown also while the Panel helper is busy
			// with it, and it has the storage.
			if err != nil && live.Running == nil {
				return nil, huma.Error503ServiceUnavailable(backupsNoAnswer, errors.New("account service: "+err.Error()))
			}
			p, admitted := requestPrincipal(ctx)
			may := func(id string) bool { return admitted && (!p.Restricted() || p.Owns(id)) }
			return &websitePutLiveOutput{Body: WebsitePutLive{Configured: err != nil || status.Configured, Running: liveJobFor(live.Running, may), Last: liveResultFor(live.Last, may)}}, nil
		})
	huma.Register(a, huma.Operation{OperationID: "put-website-copy-live", Method: http.MethodPost, Path: path, DefaultStatus: http.StatusAccepted, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary: "Put a test copy live", Description: "Starts the job that fills the live website in the address from its test copy. The live website is backed up first, and nothing starts without backup storage. It answers 503 while it is filled, and keeps its domain, certificates, database name and password, keys, protected folders, blocked addresses, PHP version, mail and DNS. When a step fails, or the panel restarts meanwhile, the job puts the website back: its files from that backup, its database as it was when it was closed. Not for a suspended website, and not for an API token. Read how it goes with GET on the same address."},
		func(ctx context.Context, in *websitePutLiveInput) (*websitePutLiveStartedOutput, error) {
			b := in.Body
			// The table (customer_routes.go) says it of the live website. A
			// copy that is another's answers as one that is not there.
			p, admitted := requestPrincipal(ctx)
			if !admitted || p.Restricted() && (!p.Owns(in.AccountID) || !p.Owns(b.CopyAccountID)) {
				return nil, huma.Error404NotFound(websiteNotFound)
			}
			if o.Backups == nil {
				return nil, huma.Error503ServiceUnavailable(backupsNotSetUp)
			}
			// The live website last: the change is recorded under its domain.
			copied, from, err := findWebsite(ctx, o, b.CopyAccountID)
			if err != nil {
				return nil, err
			}
			site, live, err := findWebsite(ctx, o, in.AccountID)
			if err != nil {
				return nil, err
			}
			noteActivityID(ctx, "copy_domain", copied.Domain)
			if b.What == "both" || b.What == "files" {
				noteActivityVariant(ctx, b.What)
			}
			if err = putLiveState(site, live); err != nil {
				return nil, err
			}
			if err = putLiveState(copied, from); err != nil {
				return nil, err
			}
			switch {
			case copied.CopyOf == nil || copied.CopyOf.Deleted || copied.CopyOf.AccountID != live.ID:
				return nil, huma.Error409Conflict(putLiveNoPair)
			case b.What != "both" && b.What != "files":
				return nil, huma.Error422UnprocessableEntity(putLiveWhat)
			case b.ConfirmDomain != site.Domain:
				return nil, huma.Error422UnprocessableEntity("Type the live website's domain, " + site.Domain + ", exactly to confirm. Nothing changed.")
			case b.ExpectedRevision == 0 || b.ExpectedCopyRevision == 0:
				return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
			case b.ExpectedRevision != live.Revision:
				return nil, huma.Error409Conflict(websiteStale)
			case b.ExpectedCopyRevision != from.Revision:
				return nil, huma.Error409Conflict(putLiveCopyStale)
			}
			status, err := o.Backups.Status(ctx)
			switch {
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(putLiveNotStarted, errors.New("account service: "+err.Error()))
			case !status.Configured && !p.Restricted():
				return nil, huma.Error409Conflict(putLiveNoStorage)
			case !status.Configured:
				return nil, huma.Error409Conflict(putLiveNoneYet)
			}
			started, err := o.Backups.PutLive(live, sitebackups.LiveCopy{Account: from, FilesOnly: b.What == "files"}, siteActor(ctx))
			switch {
			case errors.Is(err, sitebackups.ErrBusy):
				return nil, huma.Error409Conflict(putLiveBusy)
			case errors.Is(err, sitebackups.ErrCopyBusy):
				return nil, huma.Error409Conflict(putLiveCopyBusy)
			case errors.Is(err, sitebackups.ErrStillClosed):
				return nil, huma.Error409Conflict(putLiveClosed)
			case errors.Is(err, sitebackups.ErrNoPutLive):
				return nil, huma.Error503ServiceUnavailable(putLiveOld)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(putLiveNotSaved, err)
			}
			return &websitePutLiveStartedOutput{Body: websitePutLiveStarted{Running: started}}, nil
		})
}

// liveJobFor and liveResultFor leave the copy's name out for a reader who has
// the live website and not the copy.
func liveJobFor(j *sitebackups.LiveJob, may func(string) bool) *sitebackups.LiveJob {
	if j == nil || may(j.Copy) {
		return j
	}
	out := *j
	out.Copy, out.CopyDomain = "", ""
	return &out
}

func liveResultFor(r *sitebackups.LiveResult, may func(string) bool) *sitebackups.LiveResult {
	if r == nil || may(r.Copy) {
		return r
	}
	out := *r
	out.Copy, out.CopyDomain = "", ""
	for _, text := range []*string{&out.Message, &out.Next, &out.Detail} {
		*text = strings.ReplaceAll(*text, r.CopyDomain, "the test copy")
	}
	return &out
}
