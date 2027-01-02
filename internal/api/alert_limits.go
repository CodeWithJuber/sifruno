package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/alerts"
)

// The limits from which alerts start (internal/alerts/limits.go). An admin's
// own session only, as the alerts themselves are.

const alertLimitsPath = "/api/v1/alerts/limits"

// AlertLimits are the limits in use and what they were at first.
type AlertLimits struct {
	Disk           int           `json:"disk" doc:"A disk volume needs attention from this percent on."`
	WebsiteDisk    int           `json:"website_disk" doc:"A website needs attention from this percent of its disk limit on."`
	WebsiteTraffic int           `json:"website_traffic" doc:"A website needs attention from this percent of its plan's traffic for the month on."`
	Standard       alerts.Limits `json:"standard" doc:"The limits until an admin sets others."`
	Revision       uint64        `json:"revision" doc:"The limits' revision, which a save names as expected_revision; 0 when never saved."`
}

type alertLimitsInput struct {
	Body struct {
		Disk             *int    `json:"disk"`
		WebsiteDisk      *int    `json:"website_disk"`
		WebsiteTraffic   *int    `json:"website_traffic"`
		ExpectedRevision *uint64 `json:"expected_revision"`
	}
}
type alertLimitsOutput struct{ Body AlertLimits }

var alertLimitsFields = []wizardField{{name: "disk", whole: true}, {name: "website_disk", whole: true}, {name: "website_traffic", whole: true}, {name: "expected_revision", whole: true}}

func registerAlertLimits(a huma.API, o Options) {
	store := func(ctx context.Context) (*alerts.LimitStore, error) {
		if o.Alerts == nil || o.Alerts.Limits() == nil {
			return nil, huma.Error503ServiceUnavailable(alertsUnavailable)
		}
		return o.Alerts.Limits(), alertsAdmin(ctx)
	}
	unreadable := func(s *alerts.LimitStore, err error) error {
		standard := alerts.StandardLimits()
		return huma.Error503ServiceUnavailable(fmt.Sprintf("The limits for alerts could not be read: the file that keeps them is damaged. Nothing was changed, and alerts start at the limits from before any were set: %d%% for the server's disk, %d%% for a website's disk space and %d%% for its traffic. Move the file named under Technical details out of the way, then set the limits again.", standard.Disk, standard.WebsiteDisk, standard.WebsiteTraffic), errors.New(s.Path()+": "+err.Error()))
	}
	body := func(r alerts.LimitRecord) *alertLimitsOutput {
		return &alertLimitsOutput{Body: AlertLimits{Disk: r.Disk, WebsiteDisk: r.WebsiteDisk, WebsiteTraffic: r.WebsiteTraffic, Standard: alerts.StandardLimits(), Revision: r.Revision}}
	}
	huma.Register(a, huma.Operation{OperationID: "get-alert-limits", Method: http.MethodGet, Path: alertLimitsPath, SkipValidateParams: true,
		Summary:     "From which limits alerts start",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401)."},
		func(ctx context.Context, _ *struct{}) (*alertLimitsOutput, error) {
			s, err := store(ctx)
			if err != nil {
				return nil, err
			}
			r, err := s.Read()
			if err != nil {
				return nil, unreadable(s, err)
			}
			return body(r), nil
		})
	huma.Register(a, huma.Operation{OperationID: "save-alert-limits", Method: http.MethodPost, Path: alertLimitsPath, MaxBodyBytes: 1024, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Set from which limits alerts start",
		Description: fmt.Sprintf("An admin's own session only, with Origin and the CSRF header. Takes disk, website_disk, website_traffic (each a whole percent from %d to %d; 422 otherwise, naming the field) and expected_revision. The next check goes by them, within 5 minutes. A full website, and one that used all its traffic, needs attention at every limit. Emails to customers about disk space do not change. A newer saved setting is kept (409).", alerts.MinLimit, alerts.MaxLimit)},
		func(ctx context.Context, in *alertLimitsInput) (*alertLimitsOutput, error) {
			s, err := store(ctx)
			if err != nil {
				return nil, err
			}
			b := in.Body
			if b.ExpectedRevision == nil || b.Disk == nil || b.WebsiteDisk == nil || b.WebsiteTraffic == nil {
				return nil, huma.Error422UnprocessableEntity("The save did not name all three limits and the saved ones it replaces, so nothing was saved. Reload the page, then save again.")
			}
			r, err := s.Save(alerts.Limits{Disk: *b.Disk, WebsiteDisk: *b.WebsiteDisk, WebsiteTraffic: *b.WebsiteTraffic}, *b.ExpectedRevision)
			var wrong *alerts.LimitError
			switch {
			case errors.As(err, &wrong):
				return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("A limit is a whole number from %d to %d, in percent. Nothing was saved.", alerts.MinLimit, alerts.MaxLimit), &huma.ErrorDetail{Location: "body." + wrong.Field, Message: wrong.Error()})
			case errors.Is(err, alerts.ErrStale):
				return nil, huma.Error409Conflict("Someone saved the limits after this page loaded them, so nothing was changed. Reload to see what is saved now, then make your change again.")
			case errors.Is(err, alerts.ErrUnreadable):
				return nil, unreadable(s, err)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable("The limits could not be saved: the panel could not write the file that keeps them. Nothing was changed. Check that the server has free disk space, then save again.", errors.New("alerts: "+err.Error()))
			}
			return body(r), nil
		})
}
