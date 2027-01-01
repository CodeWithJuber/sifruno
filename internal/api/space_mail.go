package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/alerts"
	"sifruno/internal/spacemail"
)

// The email to a customer whose website runs out of disk space
// (internal/spacemail). An admin's own session only, as the alerts are: the
// answer names customers' addresses and websites.

const spaceMailPath = "/api/v1/alerts/customers"

// SpaceMail is the setting, what it means now, and how the last emails went.
type SpaceMail struct {
	Enabled    bool            `json:"enabled"`
	AccountSet bool            `json:"account_set" doc:"Whether an email account is saved to send through."`
	Percent    int             `json:"percent" doc:"A website is near its limit from this share of its disk space on."`
	Checked    bool            `json:"checked" doc:"False until the first check after the panel started: websites and reachable then say nothing."`
	Websites   int             `json:"websites" doc:"How many websites are near or at their disk limit now."`
	Reachable  int             `json:"reachable" doc:"How many of them have a customer with an email address."`
	Sent       []SpaceMailSent `json:"sent" doc:"The last emails, the newest first: one entry for each website, address and point, for 30 days."`
	Revision   uint64          `json:"revision" doc:"The setting's revision, which a save names as expected_revision; 0 when never saved."`
}

// SpaceMailSent is how the last email about one website to one address went.
type SpaceMailSent struct {
	At        time.Time `json:"at"`
	Domain    string    `json:"domain"`
	Address   string    `json:"address"`
	Full      bool      `json:"full" doc:"It said that the website is full; false: that it is near its limit."`
	Delivered bool      `json:"delivered"`
	Unknown   bool      `json:"unknown" doc:"The message was handed over and the mail server never answered, so it may have arrived. It is not sent again."`
	Again     bool      `json:"again" doc:"It was not sent, and the panel tries again by itself."`
	Reason    string    `json:"reason"`
	Technical string    `json:"technical"`
}

type spaceMailInput struct {
	Body struct {
		Enabled          *bool   `json:"enabled"`
		ExpectedRevision *uint64 `json:"expected_revision"`
	}
}
type spaceMailOutput struct{ Body SpaceMail }

var spaceMailFields = []wizardField{{name: "enabled", flag: true}, {name: "expected_revision", whole: true}}

func registerSpaceMail(a huma.API, o Options) {
	ready := func(ctx context.Context) error {
		if o.SpaceMail == nil {
			return huma.Error503ServiceUnavailable("This panel keeps no record of websites' disk use, so it cannot write to customers about it. Nothing was changed. Restart Sifruno; if it keeps happening, check the Sifruno service log.")
		}
		return alertsAdmin(ctx)
	}
	unreadable := func(err error) error {
		return huma.Error503ServiceUnavailable("The setting of emails to customers could not be read: the file that keeps it is damaged. Nothing was changed, and no customer is emailed. Move the file named under Technical details out of the way, then turn the emails on again.", errors.New(o.SpaceMail.Path()+": "+err.Error()))
	}
	answer := func() (*spaceMailOutput, error) {
		s, err := o.SpaceMail.Status()
		if err != nil {
			return nil, unreadable(err)
		}
		out := SpaceMail{Enabled: s.Enabled, Percent: alerts.WebsiteDiskNearPercent, Checked: s.Known, Websites: s.Near, Reachable: s.Reachable, Sent: []SpaceMailSent{}, Revision: s.Revision}
		for _, e := range s.Sent {
			out.Sent = append(out.Sent, SpaceMailSent{At: e.At, Domain: e.Domain, Address: e.Address, Full: e.Full, Delivered: e.Delivered, Unknown: e.Unknown, Again: e.Again, Reason: e.Reason, Technical: e.Technical})
		}
		if o.Outmail != nil {
			_, out.AccountSet, _ = o.Outmail.Account()
		}
		return &spaceMailOutput{Body: out}, nil
	}
	huma.Register(a, huma.Operation{OperationID: "get-customer-emails", Method: http.MethodGet, Path: spaceMailPath, SkipValidateParams: true,
		Summary:     "Whether customers are emailed when a website runs out of disk space",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). Names the addresses the last emails went to."},
		func(ctx context.Context, _ *struct{}) (*spaceMailOutput, error) {
			if err := ready(ctx); err != nil {
				return nil, err
			}
			return answer()
		})
	huma.Register(a, huma.Operation{OperationID: "save-customer-emails", Method: http.MethodPost, Path: spaceMailPath, MaxBodyBytes: 1024, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Turn emails to customers about disk space on or off",
		Description: "An admin's own session only, with Origin and the CSRF header. Takes enabled and expected_revision. On: a customer with an email address gets one email when a website of theirs has used 80% of its disk space and one when it is full; a reseller gets them for its customers' websites. Websites that are there already are written about at once. A newer saved setting is kept (409)."},
		func(ctx context.Context, in *spaceMailInput) (*spaceMailOutput, error) {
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
			err := o.SpaceMail.Save(*in.Body.Enabled, *in.Body.ExpectedRevision)
			switch {
			case errors.Is(err, spacemail.ErrStale):
				return nil, huma.Error409Conflict(outmailStale)
			case errors.Is(err, spacemail.ErrUnreadable):
				return nil, unreadable(err)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(outmailUnwritable, errors.New("spacemail: "+err.Error()))
			}
			return answer()
		})
}
