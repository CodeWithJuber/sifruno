package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/resetmail"
)

// The link that lets a customer who forgot its password choose a new one
// (internal/resetmail, and the routes in internal/operator/password_reset.go).
// Turning it on is an admin's own session only, as the other emails to
// customers are: the answer names customers and their addresses.

const resetMailPath = "/api/v1/alerts/customers/password"

// ResetMail is the setting and how the last emails went.
type ResetMail struct {
	Enabled    bool            `json:"enabled"`
	AccountSet bool            `json:"account_set" doc:"Whether an email account is saved to send through."`
	AddressSet bool            `json:"address_set" doc:"Whether the panel has an address of its own. Without one a link would open nothing on another computer, so none is sent."`
	Sent       []ResetMailSent `json:"sent" doc:"The last 20 emails since the panel started, the newest first. A link itself is never answered."`
	Revision   uint64          `json:"revision" doc:"The setting's revision, which a save names as expected_revision; 0 when never saved."`
}

// ResetMailSent is how one email went.
type ResetMailSent struct {
	At        time.Time `json:"at"`
	Username  string    `json:"username"`
	Address   string    `json:"address"`
	Changed   bool      `json:"changed" doc:"It said that the password was changed; otherwise it brought the link."`
	Delivered bool      `json:"delivered"`
	Unknown   bool      `json:"unknown" doc:"The message was handed over and the mail server never answered, so it may have arrived."`
	Again     bool      `json:"again" doc:"The mail server refused it for now, and the panel tries again by itself."`
	Reason    string    `json:"reason"`
	Technical string    `json:"technical"`
}

type resetMailOutput struct{ Body ResetMail }

var resetMailFields = []wizardField{{name: "enabled", flag: true}, {name: "expected_revision", whole: true}}

func registerResetMail(a huma.API, o Options) {
	ready := func(ctx context.Context) error {
		if o.ResetMail == nil {
			return huma.Error503ServiceUnavailable(outmailUnavailable)
		}
		return alertsAdmin(ctx)
	}
	unreadable := func(err error) error {
		return huma.Error503ServiceUnavailable("The setting of links for a forgotten password could not be read: the file that keeps it is damaged. Nothing was changed, and no customer is sent a link. Move the file named under Technical details out of the way, then turn the links on again.", errors.New(o.ResetMail.Path()+": "+err.Error()))
	}
	answer := func() (*resetMailOutput, error) {
		s, err := o.ResetMail.Status()
		if err != nil {
			return nil, unreadable(err)
		}
		out := ResetMail{Enabled: s.Enabled, Sent: []ResetMailSent{}, Revision: s.Revision, AddressSet: o.Operator != nil && o.Operator.PublicAddress() != ""}
		for _, e := range s.Sent {
			out.Sent = append(out.Sent, ResetMailSent(e))
		}
		if o.Outmail != nil {
			_, out.AccountSet, _ = o.Outmail.Account()
		}
		return &resetMailOutput{Body: out}, nil
	}
	huma.Register(a, huma.Operation{OperationID: "get-password-links", Method: http.MethodGet, Path: resetMailPath, SkipValidateParams: true,
		Summary:     "Whether a customer who forgot its password is emailed a link",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). Names the customers and addresses of the last emails."},
		func(ctx context.Context, _ *struct{}) (*resetMailOutput, error) {
			if err := ready(ctx); err != nil {
				return nil, err
			}
			return answer()
		})
	huma.Register(a, huma.Operation{OperationID: "save-password-links", Method: http.MethodPost, Path: resetMailPath, MaxBodyBytes: 1024, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Turn links for a forgotten password on or off",
		Description: "An admin's own session only, with Origin and the CSRF header. Takes enabled and expected_revision. On: the sign-in page offers a link by email to a customer whose login is set up, turned on and has an address. The link works once and for an hour, and the new password also takes a code from the login's authenticator app. Admins, the people a customer added and a reseller's customers get none. A newer saved setting is kept (409)."},
		func(ctx context.Context, in *spaceMailInput) (*resetMailOutput, error) {
			if err := ready(ctx); err != nil {
				return nil, err
			}
			if in.Body.ExpectedRevision == nil || in.Body.Enabled == nil {
				return nil, huma.Error422UnprocessableEntity(outmailNoRevision)
			}
			if *in.Body.Enabled {
				noteActivityVariant(ctx, "on")
			} else {
				noteActivityVariant(ctx, "off")
			}
			err := o.ResetMail.Save(*in.Body.Enabled, *in.Body.ExpectedRevision)
			switch {
			case errors.Is(err, resetmail.ErrStale):
				return nil, huma.Error409Conflict(outmailStale)
			case errors.Is(err, resetmail.ErrUnreadable):
				return nil, unreadable(err)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(outmailUnwritable, errors.New("resetmail: "+err.Error()))
			}
			return answer()
		})
}
