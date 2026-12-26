package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/alerts"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
)

// Outgoing email (internal/outmail) and alerts by email
// (internal/alerts/email.go). The account holds a password, so these are an
// admin's own session only, as the alerts routes are: the customer table
// refuses a restricted session (adminOnly) and no token area holds them. The
// password is taken in and never answered, noted or logged.

const (
	outgoingEmailPath     = "/api/v1/outgoing-email"
	outgoingEmailTestPath = "/api/v1/outgoing-email/test"
	setupLinkEmailPath    = "/api/v1/outgoing-email/setup-link"
	alertEmailPath        = "/api/v1/alerts/email"
)

// OutgoingEmail is the saved account without its password.
type OutgoingEmail struct {
	Set           bool   `json:"set" doc:"Whether an account is saved."`
	Server        string `json:"server"`
	Port          int    `json:"port"`
	Security      string `json:"security" doc:"tls (TLS from the start) or starttls; empty when none is saved."`
	Username      string `json:"username"`
	PasswordSaved bool   `json:"password_saved" doc:"Whether a password is saved. It is never answered."`
	FromName      string `json:"from_name"`
	FromAddress   string `json:"from_address"`
	Revision      uint64 `json:"revision" doc:"The settings' revision, which a save names as expected_revision; 0 when never saved."`
}

// OutgoingEmailBody is a save, or with remove a removal.
type OutgoingEmailBody struct {
	Server           string  `json:"server,omitempty"`
	Port             int     `json:"port,omitempty"`
	Security         string  `json:"security,omitempty"`
	Username         string  `json:"username,omitempty"`
	Password         *string `json:"password,omitempty" doc:"Leave out to keep the saved one, which is refused when the server or user name changes."`
	FromName         string  `json:"from_name,omitempty"`
	FromAddress      string  `json:"from_address,omitempty"`
	Remove           bool    `json:"remove,omitempty" doc:"Forget the account and its password."`
	ExpectedRevision *uint64 `json:"expected_revision"`
}

// OutgoingEmailTest is what a message sent now came to: a test, or a setup
// link.
type OutgoingEmailTest struct {
	At        time.Time `json:"at"`
	Delivered bool      `json:"delivered"`
	Unknown   bool      `json:"unknown" doc:"The message was handed over and the mail server never answered, so it may have arrived."`
	Reason    string    `json:"reason" doc:"What happened, in plain words."`
	Technical string    `json:"technical" doc:"The step and the mail server's reply, shortened and without credentials; empty when it was sent."`
}

// AlertEmail is who is emailed alerts, and how the last one to each went.
type AlertEmail struct {
	Enabled    bool                 `json:"enabled"`
	Recipients []string             `json:"recipients"`
	Deliveries []AlertEmailDelivery `json:"deliveries" doc:"The last alert emailed to each recipient that was sent one, in the same order."`
	AccountSet bool                 `json:"account_set" doc:"Whether an email account is saved to send through."`
	Revision   uint64               `json:"revision"`
}

// AlertEmailDelivery is how the last alert to one address went.
type AlertEmailDelivery struct {
	Address string `json:"address"`
	alerts.EmailDelivery
	Next string `json:"next" doc:"again: the address is still to be told and the panel tries again; refused: the mail server refused the address for good, so what needs attention now is not sent to it again; empty: nothing is left to send."`
}

type AlertRecipient struct {
	Address string `json:"address"`
}

type AlertEmailBody struct {
	Enabled          *bool            `json:"enabled"`
	Recipients       []AlertRecipient `json:"recipients"`
	ExpectedRevision *uint64          `json:"expected_revision"`
}

type outgoingEmailInput struct{ Body OutgoingEmailBody }
type outgoingEmailOutput struct{ Body OutgoingEmail }
type outgoingEmailTestInput struct {
	Body struct {
		To string `json:"to"`
	}
}
type outgoingEmailTestOutput struct{ Body OutgoingEmailTest }
type setupLinkEmailInput struct {
	Body struct {
		Username string `json:"username" doc:"The customer's login, or a person's."`
		Token    string `json:"token" doc:"The secret of its setup link: what follows # in the link. It shows that the caller holds the link."`
		To       string `json:"to"`
	}
}
type alertEmailInput struct{ Body AlertEmailBody }
type alertEmailOutput struct{ Body AlertEmail }

// outgoingEmailFields are each POST's keys for prepareStrictJSON. port must
// be a positive number here, so that Huma cannot fail on it and answer with
// the body, password and all.
var (
	outgoingEmailFields = []wizardField{{name: "server"}, {name: "port", whole: true, optionalLimit: true}, {name: "security"}, {name: "username"}, {name: "password"},
		{name: "from_name"}, {name: "from_address"}, {name: "remove", flag: true}, {name: "expected_revision", whole: true}}
	outgoingEmailTestFields = []wizardField{{name: "to"}}
	setupLinkEmailFields    = []wizardField{{name: "username"}, {name: "token"}, {name: "to"}}
	alertEmailFields        = []wizardField{{name: "enabled", flag: true}, {name: "recipients", rows: true}, {name: "expected_revision", whole: true}}
)

const (
	outmailUnavailable = "This panel was started without a place to keep the email account, so nothing can be shown, saved or sent. Restart Sifruno; if it keeps happening, check the Sifruno service log."
	outmailStale       = "Someone saved these settings after this page loaded them, so nothing was changed. Reload to see what is saved now, then make your change again."
	outmailUnwritable  = "The settings could not be saved: the panel could not write the file that keeps them. Nothing was changed. Check that the server has free disk space, then save again."
	outmailNoRevision  = "The save did not say which saved settings it replaces, so nothing was saved. Reload the page, then save again."
)

var outmailLabels = map[string]string{
	"server": "The server name", "port": "The port", "security": "The kind of encryption", "username": "The user name",
	"password": "The password", "from_name": "The From name", "from_address": "The From address",
}

// setupLinkText is the message that brings a customer its setup link. It says
// what the message an admin copies says (setupMessage in
// web/src/lib/setup-welcome.ts); testdata/setup-email.txt holds both to it.
func setupLinkText(l operator.WaitingLink) string {
	greeting := strings.TrimSpace(l.Name)
	if greeting == "" {
		greeting = l.Username
	}
	address, _, _ := strings.Cut(l.URL, "/setup#")
	return "Hello " + greeting + ",\n\n" +
		"Your login to your website panel is ready to set up. Open this link to choose a password and connect an authenticator app:\n" +
		l.URL + "\n\n" +
		"The link works once, and only for 24 hours. Before you open it, have an authenticator app on your phone, such as Google Authenticator, Microsoft Authenticator or 1Password.\n\n" +
		"Your username is " + l.Username + ".\n\n" +
		"After setup, sign in here: " + address + "\n\n" +
		"Keep this message to yourself: whoever opens the link first gets the login.\n"
}

func outmailUnreadable(path, what string) error {
	return huma.Error503ServiceUnavailable("The "+what+" could not be read: the file that keeps it is damaged. Nothing was changed. Move the file named under Technical details out of the way, then set it up again.", errors.New(path))
}

func registerOutgoingEmail(a huma.API, o Options) {
	// ready refuses anyone but an admin's own session (the second lock), and
	// a panel without the stores.
	ready := func(ctx context.Context, needed bool) error {
		if !needed {
			return huma.Error503ServiceUnavailable(outmailUnavailable)
		}
		return alertsAdmin(ctx)
	}
	account := func() (*outgoingEmailOutput, error) {
		s, err := o.Outmail.Store().Read()
		if err != nil {
			return nil, outmailUnreadable(o.Outmail.Store().Path(), "email account")
		}
		v := s.View()
		return &outgoingEmailOutput{Body: OutgoingEmail{Set: s.Set(), Server: v.Server, Port: v.Port, Security: v.Security, Username: v.Username, PasswordSaved: v.PasswordSaved, FromName: v.FromName, FromAddress: v.FromAddress, Revision: v.Revision}}, nil
	}
	huma.Register(a, huma.Operation{OperationID: "get-outgoing-email", Method: http.MethodGet, Path: outgoingEmailPath, SkipValidateParams: true,
		Summary:     "The email account the panel sends through",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). The password is never answered, only whether one is saved."},
		func(ctx context.Context, _ *struct{}) (*outgoingEmailOutput, error) {
			if err := ready(ctx, o.Outmail != nil); err != nil {
				return nil, err
			}
			return account()
		})

	huma.Register(a, huma.Operation{OperationID: "save-outgoing-email", Method: http.MethodPost, Path: outgoingEmailPath, MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Save or remove the email account",
		Description: "An admin's own session only, with Origin and the CSRF header. Takes server, port, security (tls or starttls), username, password, from_name, from_address and expected_revision; password may be left out to keep the saved one while server and username stay as they are. remove: true forgets the account. A field that cannot be saved: 422. A newer saved setting is kept (409). Nothing is sent."},
		func(ctx context.Context, in *outgoingEmailInput) (*outgoingEmailOutput, error) {
			if err := ready(ctx, o.Outmail != nil); err != nil {
				return nil, err
			}
			b := in.Body
			if b.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity(outmailNoRevision)
			}
			var err error
			if b.Remove {
				noteActivityVariant(ctx, "removed")
				_, err = o.Outmail.Store().Remove(*b.ExpectedRevision)
			} else {
				_, err = o.Outmail.Store().Save(outmail.Change{Server: b.Server, Port: b.Port, Security: b.Security, Username: b.Username, Password: b.Password, FromName: b.FromName, FromAddress: b.FromAddress}, *b.ExpectedRevision)
			}
			var field *outmail.FieldError
			switch {
			case errors.As(err, &field):
				return nil, huma.Error422UnprocessableEntity(outmailLabels[field.Field]+" "+field.Reason+" Nothing was saved. Correct it, then save again.", &huma.ErrorDetail{Location: "body." + field.Field, Message: "outmail: " + field.Field + " failed the check"})
			case errors.Is(err, outmail.ErrStale):
				return nil, huma.Error409Conflict(outmailStale)
			case errors.Is(err, outmail.ErrUnreadable):
				return nil, outmailUnreadable(o.Outmail.Store().Path(), "email account")
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(outmailUnwritable)
			}
			return account()
		})

	huma.Register(a, huma.Operation{OperationID: "send-test-email", Method: http.MethodPost, Path: outgoingEmailTestPath, MaxBodyBytes: 1024, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Send a test email through the saved account",
		Description: "An admin's own session only, with Origin and the CSRF header; the body is {\"to\": one address}. Sends a message marked as a test now and answers what happened, waiting at most 30 seconds for the mail server. No account saved, or not one address: 422."},
		func(ctx context.Context, in *outgoingEmailTestInput) (*outgoingEmailTestOutput, error) {
			if err := ready(ctx, o.Outmail != nil); err != nil {
				return nil, err
			}
			if !outmail.ValidAddress(in.Body.To) {
				return nil, huma.Error422UnprocessableEntity("The test was not sent: enter one email address to send it to, such as admin@example.com.", &huma.ErrorDetail{Location: "body.to", Message: "outmail: not one address"})
			}
			if _, set, err := o.Outmail.Account(); err != nil {
				return nil, outmailUnreadable(o.Outmail.Store().Path(), "email account")
			} else if !set {
				return nil, huma.Error422UnprocessableEntity("No test was sent: no email account is saved. Enter one and save it, then send a test.")
			}
			host, _ := os.Hostname()
			if host == "" {
				host = "this server"
			}
			// A page waits here, so the mail server's answer to the message gets
			// no more than the rest of the limit.
			ctx, cancel := context.WithTimeout(ctx, outmail.SendTimeout)
			defer cancel()
			r := o.Outmail.Send(ctx, outmail.Message{To: in.Body.To, Subject: "Test email from Sifruno",
				Text: "Test email from Sifruno on " + host + ". It shows that the panel can send through the saved account. Nothing needs attention because of this message.\n"})
			noteEmailResult(ctx, r)
			return &outgoingEmailTestOutput{Body: OutgoingEmailTest{At: time.Now().UTC(), Delivered: r.Delivered, Unknown: r.Kind == outmail.KindUnknown, Reason: r.Reason, Technical: r.Technical}}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "email-setup-link", Method: http.MethodPost, Path: setupLinkEmailPath, MaxBodyBytes: 1024, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Email a customer its setup link",
		Description: "An admin's own session only, with Origin and the CSRF header; the body is username, token (what follows # in the setup link) and to, one address. Sends a message with fixed words through the saved account now, waiting at most 30 seconds for the mail server, and answers what happened. The panel keeps only a link's hash, so the caller must hold the link: one that no longer works, belongs to another login or is an admin's gets 404. No account saved, not one address, a login whose sign-in is off (its link opens nothing), or a panel without an address of its own (a link would open nothing elsewhere): 422. The address and the link are neither kept nor written to Activity."},
		func(ctx context.Context, in *setupLinkEmailInput) (*outgoingEmailTestOutput, error) {
			if err := ready(ctx, o.Outmail != nil && o.Operator != nil); err != nil {
				return nil, err
			}
			if !outmail.ValidAddress(in.Body.To) {
				return nil, huma.Error422UnprocessableEntity("The link was not sent: enter one email address to send it to, such as customer@example.com.", &huma.ErrorDetail{Location: "body.to", Message: "outmail: not one address"})
			}
			link, waiting := o.Operator.CustomerLink(in.Body.Username, in.Body.Token)
			if !waiting && o.Operator.CustomerOff(in.Body.Username) {
				return nil, huma.Error422UnprocessableEntity("The link was not sent: sign-in is turned off for this login, or for the customer it belongs to, so a setup link opens nothing. Turn sign-in on, then make a new link from their row.")
			}
			if !waiting {
				return nil, huma.Error404NotFound("The link was not sent, because it does not work any more: it was used, it ran out, or a newer one replaced it.")
			}
			noteActivityID(ctx, "username", link.Username)
			if link.URL == "" {
				return nil, huma.Error422UnprocessableEntity("The link was not sent: the panel has no address of its own, so it would open nothing on another computer. Give the panel its own address first (Settings, Panel address), then make a new link.")
			}
			if _, set, err := o.Outmail.Account(); err != nil {
				return nil, outmailUnreadable(o.Outmail.Store().Path(), "email account")
			} else if !set {
				return nil, huma.Error422UnprocessableEntity("The link was not sent: no email account is saved. An admin saves one on Settings, under Alerts.")
			}
			ctx, cancel := context.WithTimeout(ctx, outmail.SendTimeout)
			defer cancel()
			r := o.Outmail.Send(ctx, outmail.Message{To: in.Body.To, Subject: "Set up your website panel login", Text: setupLinkText(link)})
			noteEmailResult(ctx, r)
			return &outgoingEmailTestOutput{Body: OutgoingEmailTest{At: time.Now().UTC(), Delivered: r.Delivered, Unknown: r.Kind == outmail.KindUnknown, Reason: r.Reason, Technical: r.Technical}}, nil
		})

	email := func() (*alertEmailOutput, error) {
		store := o.Alerts.Email()
		r, err := store.Read()
		if err != nil {
			return nil, outmailUnreadable(store.Path(), "record of alerts by email")
		}
		out := AlertEmail{Enabled: r.Enabled, Recipients: r.Addresses(), Deliveries: []AlertEmailDelivery{}, Revision: r.Revision}
		next := o.Alerts.EmailNext(r)
		for i, reader := range r.Readers {
			if reader.Last != nil {
				out.Deliveries = append(out.Deliveries, AlertEmailDelivery{Address: reader.Address, EmailDelivery: *reader.Last, Next: next[i]})
			}
		}
		if o.Outmail != nil {
			_, out.AccountSet, _ = o.Outmail.Account()
		}
		return &alertEmailOutput{Body: out}, nil
	}
	huma.Register(a, huma.Operation{OperationID: "get-alert-emails", Method: http.MethodGet, Path: alertEmailPath, SkipValidateParams: true,
		Summary:     "Who is emailed alerts",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401)."},
		func(ctx context.Context, _ *struct{}) (*alertEmailOutput, error) {
			if err := ready(ctx, o.Alerts != nil && o.Alerts.Email() != nil); err != nil {
				return nil, err
			}
			return email()
		})

	huma.Register(a, huma.Operation{OperationID: "save-alert-emails", Method: http.MethodPost, Path: alertEmailPath, MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Turn alerts by email on or off, and set who gets them",
		Description: "An admin's own session only, with Origin and the CSRF header. Takes enabled, recipients (at most 5 objects with an address) and expected_revision. On with no address, or an address that is not one: 422. A newer saved setting is kept (409). The webhook is not changed."},
		func(ctx context.Context, in *alertEmailInput) (*alertEmailOutput, error) {
			if err := ready(ctx, o.Alerts != nil && o.Alerts.Email() != nil); err != nil {
				return nil, err
			}
			if in.Body.ExpectedRevision == nil || in.Body.Enabled == nil || in.Body.Recipients == nil {
				return nil, huma.Error422UnprocessableEntity(outmailNoRevision)
			}
			list := make([]string, len(in.Body.Recipients))
			for i, r := range in.Body.Recipients {
				list[i] = r.Address
			}
			store := o.Alerts.Email()
			_, err := store.SaveSettings(*in.Body.Enabled, list, *in.Body.ExpectedRevision)
			switch {
			case errors.Is(err, alerts.ErrRecipients):
				return nil, huma.Error422UnprocessableEntity("The addresses were not saved: "+alerts.ErrRecipients.Error()+". Correct them, then save again.", &huma.ErrorDetail{Location: "body.recipients", Message: "alerts: the addresses failed the check"})
			case errors.Is(err, alerts.ErrNoRecipients):
				return nil, huma.Error422UnprocessableEntity("Alerts by email cannot be on without an address, so nothing was saved. Add an address, or turn them off.", &huma.ErrorDetail{Location: "body.recipients", Message: "alerts: no address"})
			case errors.Is(err, alerts.ErrStale):
				return nil, huma.Error409Conflict(outmailStale)
			case errors.Is(err, alerts.ErrUnreadable):
				return nil, outmailUnreadable(store.Path(), "record of alerts by email")
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(outmailUnwritable)
			}
			return email()
		})
}

// noteEmailResult has Activity say what came of an email the panel was asked
// to send: the request itself is answered 200 either way, since the answer
// says why nothing went out.
func noteEmailResult(ctx context.Context, r outmail.Result) {
	switch {
	case r.Delivered:
	case r.Kind == outmail.KindUnknown:
		noteActivityVariant(ctx, "unknown")
	default:
		noteActivityVariant(ctx, "not-sent")
	}
}
