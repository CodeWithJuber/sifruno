package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// What one mailbox does by itself, for the Email page: an automatic reply,
// and where mail that looks like spam goes (internal/hostaccounts,
// mailsettings.go). Who may change a mailbox may change these. Every answer
// is a read of the mail server: the panel keeps no copy, and a reply's text
// is in no log line, error or activity entry.

// WebsiteMailboxSettings is one mailbox's settings as the page reads them.
type WebsiteMailboxSettings struct {
	AccountID string                      `json:"account_id"`
	Revision  uint64                      `json:"revision" doc:"The website's revision, for expected_revision."`
	Domain    string                      `json:"domain"`
	Name      string                      `json:"name" doc:"The part before the @."`
	Reply     hostaccounts.AutomaticReply `json:"reply" doc:"The automatic reply. Off, it may still have the subject and text of the last one. first_day and last_day are whole days (YYYY-MM-DD) in timezone, each left out for none."`
	Spam      hostaccounts.SpamHandling   `json:"spam" doc:"folder is junk or inbox: where mail that looks like spam goes. never and always are senders: whole addresses, or @domain for everyone there."`
	Others    int                         `json:"others,omitempty" doc:"Rules and senders of this mailbox that this panel did not make. They stay as they are."`
	Today     string                      `json:"today" doc:"The day it is on the server, in timezone."`
	Timezone  string                      `json:"timezone" doc:"The server's time zone, in which a reply's days begin and end."`
	Version   string                      `json:"version" doc:"What these settings are now, for expected_version."`
}

type websiteMailboxSettingsOutput struct{ Body WebsiteMailboxSettings }

type websiteMailboxSettingsInput struct {
	AccountID string `path:"account_id"`
	Name      string `path:"name" doc:"The mailbox's name, the part before the @."`
}

type WebsiteMailboxReplyBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedVersion  string `json:"expected_version" doc:"The version of the mailbox's settings the page showed. 409 when they changed since."`
	Name             string `json:"name"`
	On               *bool  `json:"on" doc:"false turns the reply off and comes with nothing else; the mail server keeps its text for the next time."`
	Subject          string `json:"subject,omitempty" doc:"At most 120 characters, and at most 294 bytes as UTF-8."`
	Text             string `json:"text,omitempty" doc:"Plain text, at most 2,047 bytes as UTF-8 with two bytes for each line's end."`
	FirstDay         string `json:"first_day,omitempty" doc:"The first day the mailbox replies, YYYY-MM-DD in the server's time zone; empty for from now on."`
	LastDay          string `json:"last_day,omitempty" doc:"The last day, which counts whole; empty for until it is turned off."`
}

type WebsiteMailboxSpamBody struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	ExpectedVersion  string   `json:"expected_version" doc:"The version of the mailbox's settings the page showed. 409 when they changed since."`
	Name             string   `json:"name"`
	Folder           string   `json:"folder" doc:"junk or inbox."`
	Never            []string `json:"never" doc:"All senders whose mail is never spam, at most 100. It counts only for a message that is proven to be from that sender's domain (DMARC). An address counts before a domain, and a domain here before one in always."`
	Always           []string `json:"always" doc:"All senders whose mail is always spam, at most 100. It goes to Junk, unless never names the sender's address, or his domain while only his domain is named here."`
}

const (
	emailSettingsOff   = "The mail server on this server was set up before Sifruno had automatic replies and spam settings, so they cannot be read or changed yet. Whoever runs this server can add them by updating Sifruno."
	emailExchangeOn    = "Automatic replies and spam settings cannot be read or changed now. Exchange was turned on in this server's mail server, and the panel helper uses its key for these settings only while Exchange is off. Whoever runs this server can turn it off by running Sifruno's installer again. Until then, replies that are on go on, and mail is sorted as it was."
	emailNoBoxToRead   = "There is no mailbox with this name. It may have been deleted. Reload the page to see the mailboxes as they are now."
	emailNoBoxAnswer   = "The mail server did not answer, so this mailbox's automatic reply and spam setting are not shown. Try again in a minute. If it keeps failing, whoever runs this server can check it."
	emailSettingsStale = "This mailbox's automatic reply or spam setting changed after you opened it, so nothing was changed now. Open it again to see it as it is, then try again."
	emailReplyDays     = "The automatic reply would be over before it begins, so nothing was changed. Choose a last day that is today or later, and not before the first day."
	emailBadReply      = "The server refused the automatic reply as written, so nothing was changed. It needs a subject of at most 120 characters, or about 95 in a script such as Chinese, and a text of about 2,000 letters, or about half as many in a script such as Arabic or Chinese; a day is a date from the calendar."
	emailBadSpam       = "The server refused the spam setting as written, so nothing was changed. Each list holds at most 100 senders, each once and on one list only: whole addresses such as name@example.com, or @example.com for everyone there, written in lowercase and without accents."

	// What an admin can do about emailSettingsOff, under Technical details.
	emailSettingsStep = "to add them, run install.sh again on the server, as root, with the options it was installed with, --email and --mail-host NAME among them; mailboxes and their mail stay"
	// And about emailExchangeOn.
	emailExchangeStep = "run install.sh again on the server, as root, with the options it was installed with, --email and --mail-host NAME among them; it turns Exchange off, and mailboxes and their mail stay"
)

// Two full lists of addresses, and a reply's text with every letter written
// as a JSON escape.
const (
	maxMailboxReplyBody = 16 << 10
	maxMailboxSpamBody  = 64 << 10
)

// mailboxSettingsError is websiteEmailError for these routes: a version that
// is too old is that of the mailbox's settings here, not of the whole email.
func mailboxSettingsError(err error, invalid string) error {
	technical := errors.New(err.Error())
	switch {
	case errors.Is(err, hostaccounts.ErrMailSettingsOff):
		return huma.Error409Conflict(emailSettingsOff, errors.New(err.Error()+"; "+emailSettingsStep))
	case errors.Is(err, hostaccounts.ErrExchangeOn):
		return huma.Error409Conflict(emailExchangeOn, errors.New(err.Error()+"; "+emailExchangeStep))
	case errors.Is(err, hostaccounts.ErrEmailStale):
		return huma.Error409Conflict(emailSettingsStale, technical)
	case errors.Is(err, hostaccounts.ErrReplyDays):
		return huma.Error422UnprocessableEntity(emailReplyDays, technical)
	}
	return websiteEmailError(err, "", invalid)
}

func registerWebsiteEmailSettings(a huma.API,
	emailSite func(ctx context.Context, id string, revision uint64, change bool) (hostaccounts.Account, emailService, error),
	limit func(ctx context.Context, id string) (func(), error)) {
	answer := func(account hostaccounts.Account, m hostaccounts.MailboxSettings) *websiteMailboxSettingsOutput {
		return &websiteMailboxSettingsOutput{Body: WebsiteMailboxSettings{AccountID: account.ID, Revision: account.Revision, Domain: m.Domain, Name: m.Name,
			Reply: m.Reply, Spam: m.Spam, Others: m.Others, Today: m.Today, Timezone: m.Timezone, Version: m.Version}}
	}

	huma.Register(a, huma.Operation{OperationID: "get-website-mailbox-settings", Method: http.MethodGet, Path: emailRoute + "/mailboxes/{name}/settings", SkipValidateParams: true,
		Summary:     "Read a mailbox's automatic reply and spam setting",
		Description: "As the mail server has them now. 404 when the website has no mailbox of this name; 409 when the mail server was set up by a release without these settings, or has Exchange on.",
	}, func(ctx context.Context, in *websiteMailboxSettingsInput) (*websiteMailboxSettingsOutput, error) {
		account, service, err := emailSite(ctx, in.AccountID, 0, false)
		if err != nil {
			return nil, err
		}
		m, err := service.MailboxSettings(ctx, account.ID, in.Name)
		switch {
		case errors.Is(err, hostaccounts.ErrMailboxNotFound), errors.Is(err, hostaccounts.ErrInvalid):
			return nil, huma.Error404NotFound(emailNoBoxToRead, errors.New(err.Error()))
		case errors.Is(err, hostaccounts.ErrUnavailable):
			return nil, huma.Error503ServiceUnavailable(emailNoBoxAnswer, errors.New(err.Error()+"; "+emailNoAnswerStep))
		case err != nil:
			return nil, mailboxSettingsError(err, emailRefused)
		}
		return answer(account, m), nil
	})

	// change is the other email changes' (registerWebsiteEmail): the website
	// at its revision, live, and within a customer's limit.
	change := func(ctx context.Context, id string, revision uint64, invalid string,
		work func(account hostaccounts.Account, service emailService) (hostaccounts.MailboxSettings, error)) (*websiteMailboxSettingsOutput, error) {
		account, service, err := emailSite(ctx, id, revision, true)
		if err != nil {
			return nil, err
		}
		if account.State != "active" {
			return nil, huma.Error409Conflict(emailNotLive, websiteSuspendedNote)
		}
		done, err := limit(ctx, account.ID)
		if err != nil {
			return nil, err
		}
		defer done()
		m, err := work(account, service)
		if err != nil {
			return nil, mailboxSettingsError(err, invalid)
		}
		return answer(account, m), nil
	}
	mutation := func(id, path, summary, description string, body int64) huma.Operation {
		const limited = " A customer's change is refused with 429 and Retry-After while another runs or after 30 within 10 minutes."
		return huma.Operation{OperationID: id, Method: http.MethodPost, Path: emailRoute + path, MaxBodyBytes: body, BodyReadTimeout: 30 * time.Second,
			SkipValidateBody: true, SkipValidateParams: true, Summary: summary, Description: description + limited}
	}
	huma.Register(a, mutation("set-website-mailbox-reply", "/mailboxes/reply", "Turn a mailbox's automatic reply on or off",
		"The mail server sends it: to each sender once in 30 days, and again after the reply or the mailbox's spam settings were changed, and never to a list, a bounce, another automatic reply or mail that looks like spam. 422 when its last day is over or before its first.", maxMailboxReplyBody),
		func(ctx context.Context, in *websiteEmailInput[WebsiteMailboxReplyBody]) (*websiteMailboxSettingsOutput, error) {
			b := in.Body
			if b.On == nil || b.ExpectedVersion == "" {
				return nil, huma.Error422UnprocessableEntity(emailRefused)
			}
			return change(ctx, in.AccountID, b.ExpectedRevision, emailBadReply, func(account hostaccounts.Account, s emailService) (hostaccounts.MailboxSettings, error) {
				// A browser's text field may end its lines as Windows does.
				return s.SetReply(ctx, account.ID, hostaccounts.ReplyInput{ExpectedRevision: account.Revision, ExpectedVersion: b.ExpectedVersion, Name: b.Name,
					On: *b.On, Subject: b.Subject, Text: strings.ReplaceAll(b.Text, "\r\n", "\n"), FirstDay: b.FirstDay, LastDay: b.LastDay}, siteActor(ctx))
			})
		})
	huma.Register(a, mutation("set-website-mailbox-spam", "/mailboxes/spam", "Choose what happens to a mailbox's spam",
		"Where mail that looks like spam goes, and the senders whose mail never or always does. Both lists replace what was there.", maxMailboxSpamBody),
		func(ctx context.Context, in *websiteEmailInput[WebsiteMailboxSpamBody]) (*websiteMailboxSettingsOutput, error) {
			b := in.Body
			if b.Never == nil || b.Always == nil || b.ExpectedVersion == "" {
				return nil, huma.Error422UnprocessableEntity(emailRefused)
			}
			return change(ctx, in.AccountID, b.ExpectedRevision, emailBadSpam, func(account hostaccounts.Account, s emailService) (hostaccounts.MailboxSettings, error) {
				return s.SetSpam(ctx, account.ID, hostaccounts.SpamInput{ExpectedRevision: account.Revision, ExpectedVersion: b.ExpectedVersion, Name: b.Name,
					Folder: b.Folder, Never: b.Never, Always: b.Always}, siteActor(ctx))
			})
		})
}
