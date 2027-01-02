package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/cronmail"
)

// The email to a customer whose website's cron job failed (internal/cronmail).
// An admin's own session only, as the disk space ones are: the answer names
// customers' addresses and websites.

const cronMailPath = "/api/v1/alerts/customers/cron"

// CronMail is the setting and how the last emails went.
type CronMail struct {
	Enabled    bool           `json:"enabled"`
	AccountSet bool           `json:"account_set" doc:"Whether an email account is saved to send through."`
	Sent       []CronMailSent `json:"sent" doc:"The last emails, the newest first: one entry for each website and address, for 30 days."`
	Unrecorded []CronMailSite `json:"unrecorded" doc:"The websites with cron jobs that the last look left out, because the results of their jobs are not kept. Empty while it is off and until the first look after the panel started."`
	Revision   uint64         `json:"revision" doc:"The setting's revision, which a save names as expected_revision; 0 when never saved."`
}

// CronMailSite names a website.
type CronMailSite struct {
	AccountID string `json:"account_id"`
	Domain    string `json:"domain"`
}

// CronMailSent is how the last email about one website to one address went.
type CronMailSent struct {
	At        time.Time `json:"at"`
	Domain    string    `json:"domain"`
	Address   string    `json:"address"`
	Jobs      int       `json:"jobs" doc:"How many failed cron jobs it named."`
	Delivered bool      `json:"delivered"`
	Unknown   bool      `json:"unknown" doc:"The message was handed over and the mail server never answered, so it may have arrived. It is not sent again."`
	Again     bool      `json:"again" doc:"It was not sent, and the panel tries again by itself."`
	Reason    string    `json:"reason"`
	Technical string    `json:"technical"`
}

type cronMailOutput struct{ Body CronMail }

var cronMailFields = []wizardField{{name: "enabled", flag: true}, {name: "expected_revision", whole: true}}

func registerCronMail(a huma.API, o Options) {
	ready := func(ctx context.Context) error {
		if o.CronMail == nil {
			return huma.Error503ServiceUnavailable("This panel has no websites set up, so it cannot write to customers about their cron jobs. Nothing was changed. Restart Sifruno; if it keeps happening, check the Sifruno service log.")
		}
		return alertsAdmin(ctx)
	}
	unreadable := func(err error) error {
		return huma.Error503ServiceUnavailable("The setting of emails to customers about cron jobs could not be read: the file that keeps it is damaged. Nothing was changed, and no customer is emailed about a cron job. Move the file named under Technical details out of the way, then turn the emails on again.", errors.New(o.CronMail.Path()+": "+err.Error()))
	}
	answer := func() (*cronMailOutput, error) {
		s, err := o.CronMail.Status()
		if err != nil {
			return nil, unreadable(err)
		}
		out := CronMail{Enabled: s.Enabled, Sent: []CronMailSent{}, Unrecorded: []CronMailSite{}, Revision: s.Revision}
		for _, w := range s.Unrecorded {
			out.Unrecorded = append(out.Unrecorded, CronMailSite{w.Website, w.Domain})
		}
		for _, e := range s.Sent {
			out.Sent = append(out.Sent, CronMailSent{At: e.At, Domain: e.Domain, Address: e.Address, Jobs: e.Jobs, Delivered: e.Delivered, Unknown: e.Unknown, Again: e.Again, Reason: e.Reason, Technical: e.Technical})
		}
		if o.Outmail != nil {
			_, out.AccountSet, _ = o.Outmail.Account()
		}
		return &cronMailOutput{Body: out}, nil
	}
	huma.Register(a, huma.Operation{OperationID: "get-cron-emails", Method: http.MethodGet, Path: cronMailPath, SkipValidateParams: true,
		Summary:     "Whether customers are emailed when a cron job of their website fails",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). Names the addresses the last emails went to."},
		func(ctx context.Context, _ *struct{}) (*cronMailOutput, error) {
			if err := ready(ctx); err != nil {
				return nil, err
			}
			return answer()
		})
	huma.Register(a, huma.Operation{OperationID: "save-cron-emails", Method: http.MethodPost, Path: cronMailPath, MaxBodyBytes: 1024, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Turn emails to customers about failed cron jobs on or off",
		Description: "An admin's own session only, with Origin and the CSRF header. Takes enabled and expected_revision. On: a customer with an email address gets one email for a website naming its cron jobs whose last run failed, by schedule, time and exit code, never by command or output; a reseller gets them for its customers' websites. A job is told of once until it has worked again or was changed, and a website brings at most one email a day. A newer saved setting is kept (409)."},
		func(ctx context.Context, in *spaceMailInput) (*cronMailOutput, error) {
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
			err := o.CronMail.Save(*in.Body.Enabled, *in.Body.ExpectedRevision)
			switch {
			case errors.Is(err, cronmail.ErrStale):
				return nil, huma.Error409Conflict(outmailStale)
			case errors.Is(err, cronmail.ErrUnreadable):
				return nil, unreadable(err)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(outmailUnwritable, errors.New("cronmail: "+err.Error()))
			}
			return answer()
		})
}
