package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// The mail queue: the messages that wait to leave this server, for an admin
// (hostaccounts README, Mail queue). Who sends most in it finds a mailbox
// someone else got into, without a login on the server. The Panel helper
// asks the mail server; a message's subject and text are never read.
//
// An admin's own session only, as for the services: it names every
// customer's senders and recipients. A customer's and a reseller's session
// is refused by the customer table, a token because the address is in no
// area of tokenAreas.

const mailQueuePath = "/api/v1/mail-queue"

const (
	// mailQueuePage is a page of the list, mailQueueMax the messages one
	// change may name.
	mailQueuePage = 50
	mailQueueMax  = 500
	mailQueueWait = time.Minute
	// maxMailQueueBody holds mailQueueMax ids.
	maxMailQueueBody = 16 << 10
)

// MailQueueReport is one page of the queue.
type MailQueueReport struct {
	Available bool                            `json:"available" doc:"False on a server that does not host email; the rest is then empty."`
	Total     int                             `json:"total" doc:"How many messages wait on the whole server."`
	Read      int                             `json:"read" doc:"How many of them this list looked at, at most 2000: those to be tried next. Senders are counted over these."`
	Matching  int                             `json:"matching" doc:"How many of those are the chosen sender's; without one, all of them."`
	Offset    int                             `json:"offset"`
	PageSize  int                             `json:"page_size"`
	Senders   []hostaccounts.MailQueueSender  `json:"senders" doc:"The senders with the most messages, at most ten."`
	Messages  []hostaccounts.MailQueueMessage `json:"messages" doc:"The longest waiting first."`
	IDs       []string                        `json:"ids" doc:"The first 500 of the matching messages, for a change of all of them."`
}

// MailQueueChangeBody names the messages to try now or to remove.
type MailQueueChangeBody struct {
	IDs []string `json:"ids" doc:"The id of each message, as the list gave it: 1 to 500, each once."`
}

type mailQueueInput struct {
	Sender string `query:"sender" doc:"Only messages of this sender, written as the list has it; <> for the mail server's own notices."`
	Offset int    `query:"offset" doc:"How many messages to pass over, up to 2000."`
}
type mailQueueOutput struct{ Body MailQueueReport }
type mailQueueChangeInput struct{ Body MailQueueChangeBody }
type mailQueueChangeOutput struct {
	Body hostaccounts.MailQueueChange
}

func isMailQueuePath(p string) bool {
	return p == mailQueuePath || strings.HasPrefix(p, mailQueuePath+"/")
}

func allowedMailQueueMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && (r.URL.Path == mailQueuePath+"/retry" || r.URL.Path == mailQueuePath+"/remove")
}

const (
	mailQueueOff     = "The panel does not run with the Panel helper here, or with an older one, so it cannot show the mail queue. Update Sifruno, then open this page again."
	mailQueueSilent  = "The Panel helper or the mail server did not answer, so the mail queue cannot be shown. Email itself may still work. Try again in a minute. If it keeps failing, look at Email on the Server health page."
	mailQueueOld     = "The mail server on this server was set up before Sifruno had the mail queue, so the panel may not look at it yet. Mailboxes and mail work as before. Run the installer again on the server to add it."
	mailQueueNoEmail = "This server does not host email, so nothing was changed."
	mailQueueBadList = "The server refused the sender or the page as it was asked for, so nothing is shown. Open the mail queue again without them."
	mailQueueBad     = "The server refused the request as it was sent, so nothing was changed. Choose 1 to 500 messages of the list, then try again. If it happens again, reload the page."
	mailQueueUnsure  = "The mail server stopped answering, so the panel cannot tell whether every message was changed. Reload the page to see what still waits."
)

// What an admin can do about it, under Technical details.
const mailQueueOldStep = "run install.sh again on the server, as root, with the options it was installed with, --email and --mail-host NAME among them; mailboxes and their mail stay"

// mailQueue is the Panel helper's side of this, or nil for a panel that runs
// without it.
func mailQueue(ctx context.Context, o Options) hostaccounts.MailQueueService {
	if o.Accounts == nil || brokerNotConfigured(ctx, o.Accounts) {
		return nil
	}
	service, _ := o.Accounts.(hostaccounts.MailQueueService)
	return service
}

func registerMailQueue(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-mail-queue", Method: http.MethodGet, Path: mailQueuePath, SkipValidateParams: true,
		Summary:     "The messages that wait to leave this server",
		Description: "An admin's own session only (a customer's: 403; an API token: 403). 50 messages a page, the longest waiting first: who each is from and to, which website sent it, and what kept it here. Never a subject or a text. 409 mail_queue_old: the mail server was set up by an older release."},
		func(ctx context.Context, in *mailQueueInput) (*mailQueueOutput, error) {
			service := mailQueue(ctx, o)
			if service == nil {
				return nil, huma.Error503ServiceUnavailable(mailQueueOff)
			}
			if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
				return nil, huma.Error403Forbidden("Only an admin of this server can see the mail queue, so nothing was shown. Sign in as an admin, then try again.")
			}
			read, cancel := context.WithTimeout(ctx, mailQueueWait)
			defer cancel()
			queue, err := service.MailQueue(read, hostaccounts.MailQueueInput{Sender: in.Sender, Offset: in.Offset, Limit: mailQueuePage})
			switch {
			case errors.Is(err, hostaccounts.ErrInvalid):
				return nil, huma.Error422UnprocessableEntity(mailQueueBadList)
			case errors.Is(err, hostaccounts.ErrMailQueueOld):
				return nil, mailQueueOldProblem(err)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(mailQueueSilent, technicalError(err))
			}
			return &mailQueueOutput{Body: MailQueueReport{Available: queue.Available, Total: queue.Total, Read: queue.Read, Matching: queue.Matching,
				Offset: in.Offset, PageSize: mailQueuePage, Senders: queue.Senders, Messages: queue.Messages, IDs: queue.IDs}}, nil
		})

	change := func(run func(hostaccounts.MailQueueService, context.Context, hostaccounts.MailQueueChangeInput, string) (hostaccounts.MailQueueChange, error)) func(context.Context, *mailQueueChangeInput) (*mailQueueChangeOutput, error) {
		return func(ctx context.Context, in *mailQueueChangeInput) (*mailQueueChangeOutput, error) {
			service := mailQueue(ctx, o)
			if service == nil {
				return nil, huma.Error503ServiceUnavailable(mailQueueOff)
			}
			// The second lock: the gate and the customer table already
			// refused anyone but an admin's own session.
			if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
				return nil, huma.Error403Forbidden("Only an admin of this server can change the mail queue, so nothing was done. Sign in as an admin, then try again.")
			}
			// The activity record gets how many, never whose.
			noteActivityID(ctx, "messages", strconv.Itoa(len(in.Body.IDs)))
			work, cancel := context.WithTimeout(ctx, mailQueueWait)
			defer cancel()
			out, err := run(service, work, hostaccounts.MailQueueChangeInput{IDs: in.Body.IDs}, siteActor(ctx))
			switch {
			case errors.Is(err, hostaccounts.ErrInvalid):
				return nil, huma.Error422UnprocessableEntity(mailQueueBad)
			case errors.Is(err, hostaccounts.ErrMailQueueOld):
				return nil, mailQueueOldProblem(err)
			case errors.Is(err, hostaccounts.ErrEmailOff):
				return nil, huma.Error409Conflict(mailQueueNoEmail)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(mailQueueUnsure, technicalError(err))
			}
			return &mailQueueChangeOutput{Body: out}, nil
		}
	}
	huma.Register(a, huma.Operation{OperationID: "retry-mail-queue", Method: http.MethodPost, Path: mailQueuePath + "/retry", MaxBodyBytes: maxMailQueueBody, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true,
		Summary:     "Try messages of the mail queue again now",
		Description: "An admin's own session, with Origin and the CSRF header. The mail server starts to deliver each of them at once, and the answer does not wait for it. done is how many it took, gone how many were not in the queue any more, failed how many it left as they are."},
		change(hostaccounts.MailQueueService.RetryQueued))
	huma.Register(a, huma.Operation{OperationID: "remove-mail-queue", Method: http.MethodPost, Path: mailQueuePath + "/remove", MaxBodyBytes: maxMailQueueBody, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true,
		Summary:     "Remove messages from the mail queue",
		Description: "An admin's own session, with Origin and the CSRF header. They are deleted for all their recipients and cannot be brought back; neither the senders nor the recipients are told. The answer is as for retry."},
		change(hostaccounts.MailQueueService.RemoveQueued))
}

func mailQueueOldProblem(err error) error {
	return &siteProblem{ErrorModel: huma.ErrorModel{Title: http.StatusText(http.StatusConflict), Status: http.StatusConflict, Detail: mailQueueOld,
		Errors: []*huma.ErrorDetail{{Message: technicalError(err).Error() + "; " + mailQueueOldStep}}}, Code: "mail_queue_old"}
}
