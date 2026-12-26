package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// Finishing the move of a website's mailboxes, once its new mail arrives here
// (internal/hostaccounts/mailfinish.go): the keys that can add old mail to
// them go, and what is still on the old server cannot be copied any more. The
// page says so before it asks (web/src/email/MailFinishPart.tsx). Nothing
// here refuses to finish because mail is left behind or still arrives
// elsewhere: that is for the person to decide.
//
// The route is the admin's own, as the others of the move
// (customer_routes.go), and an API token may not use it (tokenRefusedEmail).

// emailMoveCopying is the code of a refusal because the mailboxes' old mail
// is being copied: the page stops that and asks again.
const emailMoveCopying = "copying"

// emailFinishWait is how long the account service has: it gives itself five
// minutes (mailFinishTimeout) and one more to answer. The page waits longer
// than this (web/src/lib/mail-finish.ts).
const emailFinishWait = 7 * time.Minute

// WebsiteMailFinishBody names the mailboxes whose move ends.
type WebsiteMailFinishBody struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	Names            []string `json:"names" doc:"1 to 100 names of mailboxes that were brought and are ready. One that is finished stays so."`
}

// emailFinishService is the broker client's side of it
// (client_mailfinish.go).
type emailFinishService interface {
	FinishMailMove(ctx context.Context, id string, in hostaccounts.MailFinishInput, actor string) (hostaccounts.MailMove, error)
}

// emailFinishError says what the broker's refusal means. Unless it says that
// nothing was finished some of the mailboxes may be, and the record says which.
func emailFinishError(err error, domain string) error {
	box := "one of the mailboxes"
	var named *hostaccounts.MailboxError
	if errors.As(err, &named) {
		box = named.Name + "@" + domain
	}
	const again = "Look at the list of mailboxes, which says how far each is, then press Finish again."
	switch {
	case errors.Is(err, hostaccounts.ErrMailFinishKey):
		return emailMoveProblem(http.StatusServiceUnavailable, emailMoveStopped, "The mail server did not confirm that the key for adding old mail to "+box+" is gone, so that mailbox is not finished. The ones before it are.", "Wait a minute, then press Finish again. If it keeps failing, check the stalwart service on this server.", err)
	case errors.Is(err, hostaccounts.ErrMailFinishState):
		const logged = "The account service's log says what it could not read (journalctl -u sifruno-broker). Put that right, then press Finish again."
		if named == nil {
			return emailMoveProblem(http.StatusServiceUnavailable, "", "This server could not read its record of the mailboxes that were brought, so nothing was finished.", logged, err)
		}
		return emailMoveProblem(http.StatusServiceUnavailable, emailMoveStopped, "This server could not read what it keeps for the move of "+box+", so that mailbox is not finished. The ones before it are.", logged, err)
	case errors.Is(err, hostaccounts.ErrMailMoveNotStarted):
		return emailMoveProblem(http.StatusServiceUnavailable, "", "The mail server or the account service on this server did not answer, so nothing was finished.", "Check that the sifruno-broker and stalwart services are running on this server, then press Finish again.", err)
	case errors.Is(err, hostaccounts.ErrMailMoveStopped):
		// Other changes of email may come between two mailboxes, and what was
		// right before the first one was not any more.
		return emailMoveProblem(http.StatusServiceUnavailable, emailMoveStopped, "This website was changed meanwhile, or the mail server stopped answering, so "+box+" is not finished. The ones before it are.", "Look at the list of mailboxes, then press Finish again. If it keeps failing, check the sifruno-broker and stalwart services on this server.", err)
	case errors.Is(err, hostaccounts.ErrMailCopyBusy) && named != nil:
		// It began just before, and did not end when it was asked to.
		return emailMoveProblem(http.StatusConflict, emailMoveStopped, "A copy of old mail into "+box+" was still running and did not stop, so that mailbox is not finished. The ones before it are.", "Wait a minute, then press Finish again.", err)
	case errors.Is(err, hostaccounts.ErrMailCopyBusy):
		return emailMoveProblem(http.StatusConflict, emailMoveCopying, "The old mail of these mailboxes is still being copied, so nothing was finished.", "Press Stop, wait until the copy has stopped, then press Finish again.", err)
	case errors.Is(err, hostaccounts.ErrMailCopyNotReady), errors.Is(err, hostaccounts.ErrMailboxNotFound):
		return emailMoveProblem(http.StatusConflict, emailMoveStopped, "One of these mailboxes was deleted here meanwhile, or is not finished being made.", again, err)
	case errors.Is(err, hostaccounts.ErrMailMoveUnsaved):
		return emailMoveProblem(http.StatusServiceUnavailable, emailMoveStopped, "This server could not write to its own disk, so "+box+" is not finished. The ones before it are.", "Check that this server has free disk space (df -h), then press Finish again.", err)
	case errors.Is(err, hostaccounts.ErrInvalid):
		return emailMoveProblem(http.StatusUnprocessableEntity, "", "The request names no mailbox, one twice, or more than 100, so nothing was finished.", emailMoveReload, err)
	case errors.Is(err, hostaccounts.ErrNotFound):
		// The website was found, so the broker does not know the route.
		return emailMoveProblem(http.StatusServiceUnavailable, "", "The account service on this server is older than this page and cannot finish a move yet, so nothing was finished.", "Restart it as root (systemctl restart sifruno-broker), then press Finish again. If that does not help, update Sifruno.", err)
	case errors.Is(err, hostaccounts.ErrConflict), errors.Is(err, hostaccounts.ErrRecovery),
		errors.Is(err, hostaccounts.ErrEmailOff), errors.Is(err, hostaccounts.ErrEmailNotHosted):
		return emailMoveError(err, domain, false)
	}
	return emailMoveProblem(http.StatusServiceUnavailable, emailMoveStopped, "The server did not confirm the change, so the panel cannot tell which mailboxes are finished.", again, err)
}

// registerWebsiteMailFinish takes what the other routes of the move use.
func registerWebsiteMailFinish(a huma.API, o Options,
	operation func(id, method, path, summary, description string) huma.Operation,
	find func(ctx context.Context, id string, revision uint64, live bool) (hostaccounts.Account, emailMoveService, error),
	shown func(hostaccounts.Account, hostaccounts.MailMove) WebsiteEmailMove) {
	type output struct{ Body WebsiteEmailMove }
	huma.Register(a, operation("finish-website-mail-move", http.MethodPost, "/finish", "Finish the move of brought mailboxes",
		"Ends the move of the named mailboxes: this server's keys for adding old mail to them go, with its lists of what was copied. The mailboxes, their mail and their passwords stay. No more old mail can be copied into them afterwards. Nothing changes on the old server, and no connection to it is needed. 409 with code copying while their old mail is being copied. Code stopped means that some may be finished: each mailbox's finish says how far it is, begun or done."),
		func(ctx context.Context, in *websiteEmailInput[WebsiteMailFinishBody]) (*output, error) {
			account, _, err := find(ctx, in.AccountID, in.Body.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			service, ok := o.Accounts.(emailFinishService)
			if !ok {
				return nil, emailFinishError(hostaccounts.ErrNotFound, account.Domain)
			}
			// The runner would find a finished mailbox on its list, also one
			// that only waits for a connection.
			if job, on := mailCopyState(o, account.ID); on && slices.ContainsFunc(in.Body.Names, func(name string) bool { return slices.Contains(job.Mailboxes, name) }) {
				return nil, emailFinishError(hostaccounts.ErrMailCopyBusy, account.Domain)
			}
			ctx, cancel := context.WithTimeout(ctx, emailFinishWait)
			defer cancel()
			m, err := service.FinishMailMove(ctx, account.ID, hostaccounts.MailFinishInput{ExpectedRevision: account.Revision, Names: in.Body.Names}, siteActor(ctx))
			if err != nil {
				return nil, emailFinishError(err, account.Domain)
			}
			return &output{shown(account, m)}, nil
		})
}
