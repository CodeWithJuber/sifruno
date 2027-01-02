package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/whmsource"
	"sifruno/internal/wizard"
)

// The card "Bring mailboxes from the old server" on a website's Email page,
// for a website that was moved here from cPanel (internal/hostaccounts/
// mailmove.go). An admin connects to the old server as for a move
// (migrations.go: the same routes, over SSH or with its WHM login), or uploads
// a backup file of it (website_email_move_file.go), looks which mailboxes it
// has, and makes the ones they tick here, with their old passwords. Their mail
// is copied afterwards (website_email_move_copy.go), the domain's new mail is
// looked for (website_email_move_arrival.go), and the move ends
// (website_email_move_finish.go). All these routes are the admin's own
// (customer_routes.go): they are about the old server, which is reached as
// root.
//
// With the WHM login the panel asks WHM what the broker asks cPanel's tools over
// SSH, and hands it on (oldMailAnswers). The login is in the panel's memory
// alone. Without it, after a restart, nobody can look or bring until the admin
// signs in to WHM again; a copy needs none and goes on.
//
// A password's hash never reaches the panel; the broker says only whether the
// old password can come along. A new password comes in the body, goes to the
// broker and is kept nowhere, like a mailbox's on its own route.
//
// The answers of a refusal are a move's (migrationProblem): why, and the next
// step. code names those the card treats in its own way.

// emailMoveService is the broker client's side of it (client_mailmove.go).
type emailMoveService interface {
	MailMove(ctx context.Context, id string) (hostaccounts.MailMove, error)
	LookMailMove(ctx context.Context, id string, in hostaccounts.MailMoveLookInput, actor string) (hostaccounts.MailMoveLook, error)
	BringMailboxes(ctx context.Context, id string, in hostaccounts.MailMoveInput, actor string) (hostaccounts.MailMove, error)
}

// WebsiteEmailMove is what the card starts from.
type WebsiteEmailMove struct {
	AccountID  string                      `json:"account_id"`
	Revision   uint64                      `json:"revision" doc:"The website's revision, for expected_revision."`
	Domain     string                      `json:"domain"`
	Offered    bool                        `json:"offered" doc:"The website was moved here from a cPanel server, or mailboxes were. For another website the page only says that it can be done."`
	SourceHost string                      `json:"source_host,omitempty" doc:"The old server, as far as it is known: where the mailboxes came from, or else the website."`
	Mailboxes  []hostaccounts.MovedMailbox `json:"mailboxes" doc:"The mailboxes that were brought. ready: it has its password. needs_password: it was not finished, and the server cannot tell which password it has; problem says why, and again that it may be brought again. making: the server is at it. copy: how far its old mail is, absent when that was never copied; up_to is the moment up to which the old server's mail is here. from_file: the mail that is here came from a backup file, whose newest message is of newest; what came to the old server later is not in it. last_from_file: the last copy, which may be on or have failed, is from one. copy_until: when this server's key for adding old mail to it ends. finish: done when its move is finished, begun when that was asked for and is not over; no old mail is copied into it any more."`
	Copy       *WebsiteMailCopy            `json:"copy,omitempty" doc:"The copy of old mail that is on, absent when none is."`
}

type WebsiteEmailLookBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Migration        string `json:"migration" doc:"The open connection to the old cPanel server, over SSH as root or with its WHM login, its SSH fingerprint confirmed; or the one that an uploaded backup file made (move/file)."`
}

type WebsiteEmailBringBody struct {
	ExpectedRevision uint64                      `json:"expected_revision"`
	Migration        string                      `json:"migration"`
	Mailboxes        []hostaccounts.BringMailbox `json:"mailboxes" doc:"1 to 20 mailboxes. password is old, or new with new_password."`
}

const (
	// The codes of the refusals the card acts on.
	emailMoveEnded     = "ended"      // connect again
	emailMoveSignedOut = "signed_out" // sign in to WHM again; a copy goes on
	emailMoveChanged   = "changed"    // look again
	emailMoveStopped   = "stopped"    // it may be done: read what is here, then go on

	emailMoveReload = "Reload the page, then try again."
	emailMoveAgain  = "Press Look again to see the mailboxes as they are now."
	emailMoveAnswer = "Wait a minute, then press Try again. If it keeps failing, check the stalwart and sifruno-broker services on this server."
)

// prepareEmailMoveJSON is prepareEmailJSON for the body that brings
// mailboxes, which is a list and may hold passwords.
func prepareEmailMoveJSON(w http.ResponseWriter, r *http.Request) bool {
	if !prepareStrictJSONWithin(w, r, []wizardField{{name: "expected_revision", whole: true}, {name: "migration"}, {name: "mailboxes", objects: true}}, hostaccounts.MaxMailMoveRequest) {
		return false
	}
	raw, err := io.ReadAll(r.Body)
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err != nil || d.Decode(&WebsiteEmailBringBody{}) != nil {
		operator.WriteError(w, 422, "invalid_request", "mailboxes must be a list of objects with name, size_mb, password and, for a new password, new_password.")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return true
}

func emailMoveProblem(status int, code, why, next string, err error) error {
	p := newMigrationProblem(status, why, next, "")
	if p.Code = code; err != nil {
		p.Technical = err.Error()
	}
	return p
}

// emailMoveError says what the broker's refusal means for the website with
// domain. bring: mailboxes were being made, not only looked at. Unless its
// code is stopped, such a refusal came before the first one, and whoever asked
// for them says so, since the page sends many in several requests.
func emailMoveError(err error, domain string, bring bool) error {
	box := "one of the mailboxes"
	var named *hostaccounts.MailboxError
	if errors.As(err, &named) {
		box = named.Name + "@" + domain
	}
	var failed *hostaccounts.MigrationError
	if errors.As(err, &failed) {
		e, code := wizard.ExplainMigration(failed, migrationAgain), ""
		// Here a connection is left with Disconnect, and then there are both
		// ways to connect.
		const check = "Check the old server's security and cPanel (cPanel support can help), then " + migrationAgain + ". "
		switch failed.Step {
		case "cpanel_tool", "cpanel_output":
			e.Next = check + "Or press Disconnect and connect with the WHM login."
		case "whm_output":
			e.Next = check + "Or press Disconnect and connect over SSH as root."
		case "whm_session":
			code, e.Why, e.Next = emailMoveSignedOut, "This panel no longer has the WHM login for the old server: it keeps it in memory only, and the panel restarted.", "Sign in to WHM again. What was brought and copied stays, and a copy that is on goes on."
		case "whm_login", "whm_tls":
			// It was good when the connection was made.
			code, e = emailMoveSignedOut, wizard.ExplainMigration(failed, "sign in to WHM again")
		}
		if code != "" {
			return emailMoveProblem(http.StatusConflict, code, e.Why, e.Next, errors.New(e.Technical))
		}
		return newMigrationProblem(http.StatusUnprocessableEntity, e.Why, e.Next, e.Technical)
	}
	switch {
	case errors.Is(err, hostaccounts.ErrMailMoveEnded):
		return emailMoveProblem(http.StatusConflict, emailMoveEnded, "The connection to the old server has ended, or what this server had unpacked of the backup file is deleted. Both last 24 hours at most.", "Connect again. The mailboxes that are here stay.", nil)
	case errors.Is(err, hostaccounts.ErrMailMoveChanged):
		return emailMoveProblem(http.StatusConflict, emailMoveChanged, box+" is gone from the old server, or its old password cannot come along.", emailMoveAgain, err)
	case errors.Is(err, hostaccounts.ErrMailMoveNotStarted):
		return emailMoveProblem(http.StatusServiceUnavailable, "", "The mail server or the Panel helper on this server did not answer.", emailMoveAnswer, err)
	case errors.Is(err, hostaccounts.ErrMailMoveUnsaved):
		return emailMoveProblem(http.StatusServiceUnavailable, emailMoveStopped, "This server could not write to its own disk while it made "+box+", so that one is not finished. The ones before it are here.", "Check that this server has free disk space (df -h), then bring the others again.", err)
	case errors.Is(err, hostaccounts.ErrMailMoveStopped):
		return emailMoveProblem(http.StatusServiceUnavailable, emailMoveStopped, "The mail server stopped answering while it made "+box+", so that one is not finished. The ones before it are here.", "Wait a minute, then bring the others again. Mail people already have here is not touched.", err)
	case errors.Is(err, hostaccounts.ErrWebmailData):
		return emailMoveProblem(http.StatusServiceUnavailable, emailMoveStopped, "Webmail on this server could not remove what an earlier mailbox of this name left there, so "+box+" was not made. The ones before it are here.", "Wait a minute, then bring the others again. If it keeps failing, check the Panel helper's log on the server (journalctl -u sifruno-broker).", err)
	case errors.Is(err, hostaccounts.ErrMailboxTaken), errors.Is(err, hostaccounts.ErrForwarderTaken):
		what := " exists here already."
		if errors.Is(err, hostaccounts.ErrForwarderTaken) {
			what = " is a forwarder here."
		}
		return emailMoveProblem(http.StatusConflict, emailMoveChanged, box+what+" It was not touched.", emailMoveAgain, err)
	case errors.Is(err, hostaccounts.ErrMailboxPasswordWeak):
		return emailMoveProblem(http.StatusUnprocessableEntity, emailMoveStopped, "The mail server refused the new password for "+box+" as easy to guess. The mailboxes before it are here.", "Choose a longer password that is not a common word, or generate one, then bring the others.", err)
	case errors.Is(err, hostaccounts.ErrEmailAllowance):
		return emailMoveProblem(http.StatusConflict, "", "The mailboxes need more than this website's email allowance.", "Raise the allowance, or make some of them smaller.", err)
	case errors.Is(err, hostaccounts.ErrMailboxLimit):
		return emailMoveProblem(http.StatusConflict, "", "A website may have at most 100 mailboxes, and with these it would have more.", "Bring fewer, or delete mailboxes nobody needs.", err)
	case errors.Is(err, hostaccounts.ErrEmailOff):
		return emailMoveProblem(http.StatusConflict, "", "This server does not host email.", "To host email here, run install.sh again on the server, as root, with --email --mail-host NAME.", err)
	case errors.Is(err, hostaccounts.ErrEmailNotHosted):
		return emailMoveProblem(http.StatusConflict, "", "Email is not on for this website.", "Reload the page, turn email on, then try again.", err)
	case errors.Is(err, hostaccounts.ErrNotFound):
		// The website was found, so the broker does not know the route.
		return emailMoveProblem(http.StatusServiceUnavailable, "", "The Panel helper on this server is older than this panel and cannot bring mailboxes yet.", "Restart it as root (systemctl restart sifruno-broker). If that does not help, update Sifruno.", err)
	case errors.Is(err, hostaccounts.ErrBusy):
		return emailMoveProblem(http.StatusServiceUnavailable, "", websiteServerBusy, emailMoveAnswer, err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return emailMoveProblem(http.StatusServiceUnavailable, "", websiteRecovery, "Check the Panel helper's log on the server (journalctl -u sifruno-broker).", err)
	case errors.Is(err, hostaccounts.ErrConflict):
		return emailMoveProblem(http.StatusConflict, "", "The website changed after the page loaded it, or the server was busy with another change.", emailMoveReload, err)
	case errors.Is(err, hostaccounts.ErrInvalid):
		return emailMoveProblem(http.StatusUnprocessableEntity, "", "The server refused the request as it was sent. Mailboxes come over a confirmed connection to a cPanel server, or from a backup file that was uploaded for this website.", "Reload the page and connect again.", err)
	case bring:
		return emailMoveProblem(http.StatusServiceUnavailable, emailMoveStopped, "The server did not confirm the change, so the panel cannot tell which mailboxes were made.", "Look at the list of mailboxes, then bring the ones that are missing.", err)
	}
	return emailMoveProblem(http.StatusServiceUnavailable, "", "The mail server or the Panel helper did not answer. Nothing was changed.", emailMoveAnswer, err)
}

// oldMailAnswers are what WHM says of the mailboxes of domain, for a connection
// made with the old server's WHM login: for such a one the broker asks cPanel
// nothing (D-0005). There are none for another connection, nor for one that the
// broker refuses with its own words, since it has ended or was not confirmed.
func oldMailAnswers(ctx context.Context, o Options, migration, domain string, look bool) (*hostaccounts.CPanelAnswers, error) {
	if o.Migrations == nil {
		return nil, nil
	}
	if m, err := o.Migrations.GetMigration(ctx, migration); err != nil || m.Via != hostaccounts.ViaWHM || m.Pinned == "" {
		return nil, nil
	}
	return o.MigrationLogins.MailAnswers(ctx, migration, domain, look)
}

// fromWHM is the broker's refusal of answers that came from WHM and not from
// cPanel's tools. WHM's own reason goes with it, which the broker does not read.
func fromWHM(answers *hostaccounts.CPanelAnswers, err error) error {
	var failed *hostaccounts.MigrationError
	if answers == nil || !errors.As(err, &failed) {
		return err
	}
	switch failed.Step {
	case "cpanel_output":
		return &hostaccounts.MigrationError{Step: "whm_output", Detail: failed.Detail}
	case "mail_domain":
		return &hostaccounts.MigrationError{Step: failed.Step, Detail: failed.Detail, Output: whmsource.DomainReason(answers.Site)}
	}
	return err
}

// registerWebsiteEmailMove takes emailSite, which finds a website at its
// revision (registerWebsiteEmail).
func registerWebsiteEmailMove(mux *routeMux, a huma.API, o Options, emailSite func(ctx context.Context, id string, revision uint64, change bool) (hostaccounts.Account, emailService, error)) {
	const route = emailRoute + "/move"
	// find is the website and the broker's move operations. live: it must be
	// active, since a suspended website's mailboxes take no sign-in.
	find := func(ctx context.Context, id string, revision uint64, live bool) (hostaccounts.Account, emailMoveService, error) {
		account, _, err := emailSite(ctx, id, revision, live)
		if err != nil {
			return account, nil, err
		}
		service, ok := o.Accounts.(emailMoveService)
		if !ok {
			return account, nil, emailMoveError(hostaccounts.ErrNotFound, account.Domain, false)
		}
		if live && account.State != "active" {
			return account, nil, emailMoveProblem(http.StatusConflict, "", "This website is suspended or not set up yet, so its mailboxes cannot change.", "Resume the website first, then try again.", nil)
		}
		return account, service, nil
	}
	shown := func(account hostaccounts.Account, m hostaccounts.MailMove) WebsiteEmailMove {
		host, moved := o.Wizard.CPanelSource(account.ID, account.Domain)
		body := WebsiteEmailMove{AccountID: account.ID, Revision: account.Revision, Domain: account.Domain, Offered: moved || len(m.Mailboxes) > 0, SourceHost: host, Mailboxes: append([]hostaccounts.MovedMailbox{}, m.Mailboxes...)}
		if m.SourceHost != "" {
			body.SourceHost = m.SourceHost
		}
		if s, on := mailCopyState(o, account.ID); on {
			body.Copy = &s
		}
		return body
	}
	// read is the record and the copy that is on, from one moment: a copy
	// that ends between the two reads would else say something the record
	// does not.
	read := func(ctx context.Context, account hostaccounts.Account, service emailMoveService) (hostaccounts.MailMove, error) {
		before, _ := mailCopyState(o, account.ID)
		m, err := service.MailMove(ctx, account.ID)
		if after, _ := mailCopyState(o, account.ID); err == nil && !reflect.DeepEqual(before, after) {
			m, err = service.MailMove(ctx, account.ID)
		}
		return m, err
	}
	operation := func(id, method, path, summary, description string) huma.Operation {
		return huma.Operation{OperationID: id, Method: method, Path: route + path, MaxBodyBytes: hostaccounts.MaxMailMoveRequest, BodyReadTimeout: 30 * time.Second,
			SkipValidateBody: true, SkipValidateParams: true, Summary: summary, Description: description}
	}

	type output struct{ Body WebsiteEmailMove }
	huma.Register(a, operation("get-website-email-move", http.MethodGet, "", "Read which mailboxes came from the old server",
		"The mailboxes of a website moved here from cPanel that were made here from the old server's, and how each ended."),
		func(ctx context.Context, in *websiteInput) (*output, error) {
			account, service, err := find(ctx, in.AccountID, 0, false)
			if err != nil {
				return nil, err
			}
			m, err := read(ctx, account, service)
			if errors.Is(err, hostaccounts.ErrNotFound) && !shown(account, m).Offered {
				// An account service without these operations, on the page of a
				// website that needs none of them.
				err = nil
			}
			if err != nil {
				return nil, emailMoveError(err, account.Domain, false)
			}
			return &output{shown(account, m)}, nil
		})

	type lookOutput struct{ Body hostaccounts.MailMoveLook }
	huma.Register(a, operation("look-website-email-move", http.MethodPost, "/look", "List the old server's mailboxes and forwarders",
		"Reads, over an open connection to the old cPanel server or out of an uploaded backup file, the mailboxes of the website's domain, the size proposed for each here and whether its password can come along. Changes nothing, except that after a look at a server the mail of mailboxes which came from it, or from backup files alone, is copied from the account that has the domain there now. status: free, or unfinished (a move here did not finish it; problem says why) can be brought; moved, mailbox, forwarder and name (not a name this server takes) cannot. forwarding says of each forwarder of the domain and of its default address whether the same can be made here (status free), what stands in the way (status, why) and which parts the old server did not show (unread); it is missing when the Panel helper is older than it. file is set for a backup file: the date of the newest message in it, and how many entries were left out: links that lead to no message of the same mailbox, special files, and files in folders that no mailbox can have. Make them with the routes for forwarders and the catch-all. 409 with code ended when the connection is over, and with code signed_out when it was made with the WHM login and the panel no longer has that, or WHM no longer takes it: what is here stays, and copies go on."),
		func(ctx context.Context, in *websiteEmailInput[WebsiteEmailLookBody]) (*lookOutput, error) {
			account, service, err := find(ctx, in.AccountID, in.Body.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			answers, err := oldMailAnswers(ctx, o, in.Body.Migration, account.Domain, true)
			if err != nil {
				return nil, emailMoveError(err, account.Domain, false)
			}
			look, err := service.LookMailMove(ctx, account.ID, hostaccounts.MailMoveLookInput{Migration: in.Body.Migration, ExpectedRevision: account.Revision, CPanel: answers}, siteActor(ctx))
			if err != nil {
				return nil, emailMoveError(fromWHM(answers, err), account.Domain, false)
			}
			return &lookOutput{look}, nil
		})

	huma.Register(a, operation("bring-website-mailboxes", http.MethodPost, "/mailboxes", "Make the old server's mailboxes here",
		"Makes mailboxes of the website's domain with the passwords they have on the old server, or with a new one. Their mail is not copied by this. All that can be refused is refused before the first is made, and then none was. Code stopped means that it ended in the middle, or that the answer was lost: those made stay."),
		func(ctx context.Context, in *websiteEmailInput[WebsiteEmailBringBody]) (*output, error) {
			account, service, err := find(ctx, in.AccountID, in.Body.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			// Asked again, and not taken from the look: the page had that since.
			answers, err := oldMailAnswers(ctx, o, in.Body.Migration, account.Domain, false)
			if err != nil {
				return nil, emailMoveError(err, account.Domain, false)
			}
			m, err := service.BringMailboxes(ctx, account.ID, hostaccounts.MailMoveInput{Migration: in.Body.Migration, ExpectedRevision: account.Revision, Mailboxes: in.Body.Mailboxes, CPanel: answers}, siteActor(ctx))
			if err != nil {
				return nil, emailMoveError(fromWHM(answers, err), account.Domain, true)
			}
			return &output{shown(account, m)}, nil
		})
	registerWebsiteMailFile(mux, a, o, find)
	registerWebsiteMailCopy(a, o, operation, find, shown, read)
	registerWebsiteMailArrival(a, o, operation, emailSite)
	registerWebsiteMailFinish(a, o, operation, find, shown)
}
