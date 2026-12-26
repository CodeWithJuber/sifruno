package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/mailmove"
)

// Copying the old mail of the mailboxes that were brought. An admin starts it
// and may close the page: the panel's runner (internal/mailmove) asks the
// account service for one mailbox after the other. The page reads how far
// each is from GET .../email/move, and what was not copied from .../report.
// Stop ends it after the messages that are on their way.
//
// The routes are the admin's own, as the others of the move
// (customer_routes.go), and an API token may not use them (tokenRefusedEmail).

// WebsiteMailCopy is a copy that is on, or waits.
type WebsiteMailCopy struct {
	Mailboxes []string   `json:"mailboxes" doc:"The mailboxes still to copy, the next one first."`
	Waiting   string     `json:"waiting,omitempty" enum:"turn,connection,suspended,retry" doc:"Why nothing is copied now. turn: another website's mail is. connection: the connection to the old server has ended, or the backup file that it was from is deleted. suspended: the website is. retry: problem is in the way, and it is tried again at retry_at. Absent: it is at the first mailbox, or about to be."`
	Problem   string     `json:"problem,omitempty" doc:"A mailbox's own problem codes, or busy, changing, no_answer, old_service or recovery."`
	RetryAt   *time.Time `json:"retry_at,omitempty"`
	Stopping  bool       `json:"stopping,omitempty" doc:"Stop was pressed, and the last messages are on their way. With problem, the account service has not confirmed it yet and is asked again."`
}

// WebsiteMailCopyBody names the mailboxes whose old mail is copied, over the
// open connection migration. Those asked for before go on over it too.
type WebsiteMailCopyBody struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	Migration        string   `json:"migration"`
	Mailboxes        []string `json:"mailboxes" doc:"1 to 100 names of mailboxes that were brought and are ready, and whose move is not finished."`
}

// emailCopyService is the broker client's side of the report
// (client_mailcopy.go).
type emailCopyService interface {
	MailCopyReport(ctx context.Context, id, name string) (hostaccounts.MailCopyReport, error)
}

func mailCopyState(o Options, id string) (WebsiteMailCopy, bool) {
	if o.MailCopies == nil {
		return WebsiteMailCopy{}, false
	}
	s, on := o.MailCopies.State(id)
	out := WebsiteMailCopy{Mailboxes: s.Names, Waiting: s.Waiting, Problem: s.Problem, Stopping: s.Stopping}
	if !s.RetryAt.IsZero() {
		at := s.RetryAt.UTC().Truncate(time.Second)
		out.RetryAt = &at
	}
	return out, on
}

// forgetMailCopy drops what is left to copy for a website that was deleted,
// or whose email was turned off.
func forgetMailCopy(o Options, id string) {
	if o.MailCopies == nil {
		return
	}
	if err := o.MailCopies.Forget(id); err != nil {
		log.Printf("mail copy: what was left to do for website %s could not be removed: %v", id, err)
	}
}

const (
	mailCopyNotSetUp = "Copying old mail is not set up on this server."
	mailCopyRestart  = "Restart Sifruno as root (systemctl restart sifruno), then reload the page."
)

// registerWebsiteMailCopy takes what the other routes of the move use.
func registerWebsiteMailCopy(a huma.API, o Options,
	operation func(id, method, path, summary, description string) huma.Operation,
	find func(ctx context.Context, id string, revision uint64, live bool) (hostaccounts.Account, emailMoveService, error),
	shown func(hostaccounts.Account, hostaccounts.MailMove) WebsiteEmailMove,
	read func(context.Context, hostaccounts.Account, emailMoveService) (hostaccounts.MailMove, error)) {
	type output struct{ Body WebsiteEmailMove }

	huma.Register(a, operation("copy-website-mail", http.MethodPost, "/copy", "Copy the old mail of brought mailboxes",
		"Starts copying the mail that the named mailboxes have on the old server, or goes on with it, and answers at once. The panel copies one mailbox after the other, also when nobody looks. A copy adds messages; it changes nothing on the old server. 409 with code ended when the connection is over. Whatever is refused changed nothing."),
		func(ctx context.Context, in *websiteEmailInput[WebsiteMailCopyBody]) (*output, error) {
			b := in.Body
			account, service, err := find(ctx, in.AccountID, b.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			if o.MailCopies == nil || o.Migrations == nil {
				return nil, emailMoveProblem(http.StatusServiceUnavailable, "", mailCopyNotSetUp, mailCopyRestart, nil)
			}
			m, err := service.MailMove(ctx, account.ID)
			if err != nil {
				return nil, emailMoveError(err, account.Domain, false)
			}
			ready := map[string]bool{}
			for _, box := range m.Mailboxes {
				ready[box.Name] = box.State == hostaccounts.MovedReady && box.Finish == ""
			}
			for _, name := range b.Mailboxes {
				if !ready[name] {
					return nil, emailMoveProblem(http.StatusConflict, "", "One of these mailboxes was deleted here meanwhile, is not finished being made, or its move is finished. Nothing was started.", "Look at the list as it is now, then press Copy the mail again.", nil)
				}
			}
			if err := openConnection(ctx, o.Migrations, b.Migration); err != nil {
				return nil, err
			}
			switch err := o.MailCopies.Start(account.ID, b.Migration, b.Mailboxes, siteActor(ctx)); {
			case errors.Is(err, mailmove.ErrInvalid):
				return nil, emailMoveProblem(http.StatusUnprocessableEntity, "", "The request names no mailbox, or one twice.", "Tick at least one mailbox, then try again.", err)
			case err != nil:
				return nil, emailMoveProblem(http.StatusServiceUnavailable, "", "The panel could not write to its own disk what is to be copied, so nothing was started.", "Check that this server has free disk space (df -h), then try again.", err)
			}
			return &output{shown(account, m)}, nil
		})

	huma.Register(a, operation("stop-website-mail-copy", http.MethodPost, "/stop", "Stop copying old mail",
		"Ends the website's copy after the messages that are on their way, and waits for that up to 40 seconds. What was copied stays, and copying again goes on from there. copy.stopping in the answer says that it has not ended yet: the panel goes on trying. Without a copy nothing changes."),
		func(ctx context.Context, in *websiteEmailInput[struct{}]) (*output, error) {
			if o.MailCopies == nil {
				return nil, emailMoveProblem(http.StatusServiceUnavailable, "", mailCopyNotSetUp, mailCopyRestart, nil)
			}
			account, service, err := find(ctx, in.AccountID, 0, false)
			if err != nil {
				// A copy is stopped also while the account service cannot say
				// which websites there are.
				if _, on := o.MailCopies.State(in.AccountID); !on {
					return nil, err
				}
				noteWebsiteDomain(ctx, o, in.AccountID)
			}
			id := in.AccountID
			if stop := o.MailCopies.Stop(ctx, id, siteActor(ctx)); stop != nil {
				return nil, emailMoveProblem(http.StatusUnprocessableEntity, "", "The server refused the request as it was sent.", "Reload the page, then try again.", stop)
			}
			var m hostaccounts.MailMove
			if err == nil {
				m, err = read(ctx, account, service)
			}
			if err != nil {
				why, next := "The copy has stopped, but the page could not read how far it is.", "Reload the page in a minute. What was copied stays."
				if _, on := o.MailCopies.State(id); on {
					why, next = "The account service on this server does not answer, so it has not confirmed yet that the copy stopped. Sifruno asks it again until it does, and copies nothing more meanwhile.", "Check the sifruno-broker service on this server, then reload the page."
				}
				return nil, emailMoveProblem(http.StatusServiceUnavailable, "", why, next, err)
			}
			return &output{shown(account, m)}, nil
		})

	type reportInput struct {
		AccountID string `path:"account_id"`
		Name      string `path:"name"`
	}
	type reportOutput struct{ Body hostaccounts.MailCopyReport }
	huma.Register(a, operation("get-website-mail-copy-report", http.MethodGet, "/report/{name}", "Read what of a mailbox was not copied",
		"The first 100 messages that stay on the old server, each with its folder, date, size and the reason, never its sender or subject; and the first 100 folders whose mail is in a folder of another name here."),
		func(ctx context.Context, in *reportInput) (*reportOutput, error) {
			account, _, err := find(ctx, in.AccountID, 0, false)
			if err != nil {
				return nil, err
			}
			service, ok := o.Accounts.(emailCopyService)
			if !ok {
				return nil, emailMoveError(hostaccounts.ErrNotFound, account.Domain, false)
			}
			report, err := service.MailCopyReport(ctx, account.ID, in.Name)
			switch {
			case errors.Is(err, hostaccounts.ErrMailboxNotFound), errors.Is(err, hostaccounts.ErrMailCopyNotReady), errors.Is(err, hostaccounts.ErrInvalid):
				return nil, emailMoveProblem(http.StatusNotFound, "", "This mailbox is not here any more, or none of its old mail was copied.", emailMoveReload, err)
			case err != nil:
				return nil, emailMoveError(err, account.Domain, false)
			}
			return &reportOutput{report}, nil
		})
}

// openConnection refuses a connection to the old server that a copy could
// not use. For which website a backup file was uploaded the account service
// knows.
func openConnection(ctx context.Context, migrations hostaccounts.MigrationService, id string) error {
	m, err := migrations.GetMigration(ctx, id)
	const again = "Connect again. What was copied stays."
	switch {
	case errors.Is(err, hostaccounts.ErrNotFound), err == nil && !time.Now().Before(m.ExpiresAt):
		return emailMoveProblem(http.StatusConflict, emailMoveEnded, "The connection to the old server has ended, or what this server had unpacked of the backup file is deleted. Both last 24 hours at most.", again, nil)
	case errors.Is(err, hostaccounts.ErrInvalid), err == nil && m.Via != hostaccounts.ViaMailFile && (m.Via != "" && m.Via != hostaccounts.ViaWHM || m.Pinned == ""):
		return emailMoveProblem(http.StatusUnprocessableEntity, "", "This is no confirmed connection to a cPanel server and no backup file uploaded for this website, and mail comes from one of these only.", again, err)
	case err != nil:
		return emailMoveProblem(http.StatusServiceUnavailable, "", "The account service on this server did not answer. Nothing was started.", emailMoveAnswer, fmt.Errorf("read the connection: %w", err))
	}
	return nil
}

// noteWebsiteDomain names the website in the record of changes when the
// account list cannot.
func noteWebsiteDomain(ctx context.Context, o Options, id string) {
	for _, j := range o.Wizard.Succeeded() {
		if j.Result.AccountID == id {
			noteActivityID(ctx, "domain", j.Domain)
			return
		}
	}
}
