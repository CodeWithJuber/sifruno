package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/alerts"
)

// Alerts (internal/alerts): what needs attention on the server, and one
// webhook address to be told. Only an admin's own session reads, saves or
// sends a test: the findings name every website on the server, and the
// settings hold a secret. A customer's session and an admin's viewing as
// a customer are refused (the customer table: adminOnly). An API token is
// refused on all three: the routes are outside the token areas (tokenArea
// in sites.go), and a token has no use for them. The webhook address is
// never in an answer, only whether one is set and its host name.

const (
	alertsPath     = "/api/v1/alerts"
	alertsTestPath = "/api/v1/alerts/test"
)

// Alerts is what Settings shows. The findings are those of the last
// evaluation (every 5 minutes), at CheckedAt; null before the first one.
type Alerts struct {
	Enabled      bool             `json:"enabled" doc:"Whether messages are sent to the webhook address."`
	WebhookSet   bool             `json:"webhook_set" doc:"Whether a webhook address is saved. The address itself is never answered."`
	WebhookHost  string           `json:"webhook_host" doc:"The saved address's host name; empty when none is saved."`
	EmailOn      bool             `json:"email_on" doc:"Whether alerts are also sent by email: turned on, with addresses and an account."`
	Findings     []alerts.Finding `json:"findings" doc:"What needs attention, as the last evaluation found it."`
	CheckedAt    *time.Time       `json:"checked_at" doc:"When the checks last ran; null before the first run."`
	LastDelivery *alerts.Delivery `json:"last_delivery" doc:"The last message sent, a test or not, and what happened; null when none was sent."`
	Revision     uint64           `json:"revision" doc:"The settings' revision, which a save names as expected_revision; 0 when never saved."`
}

// AlertsBody is a save: on/off, and a new address when the key is there
// ("" removes it; a missing key keeps the saved one).
type AlertsBody struct {
	Enabled          *bool   `json:"enabled"`
	Webhook          *string `json:"webhook,omitempty" doc:"A new webhook address, an https:// address; an empty string removes it; leave the key out to keep the saved one."`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a save over a newer one is refused (409)."`
}
type alertsInput struct{ Body AlertsBody }
type alertsOutput struct{ Body Alerts }

// The alerts, alerts by email, emails to customers, outgoing email and the
// event webhooks (webhooks.go) share one gate (api.go).
func isAlertsPath(p string) bool {
	return p == alertsPath || p == alertsTestPath || p == alertLimitsPath || p == alertEmailPath || p == spaceMailPath || p == cronMailPath || p == resetMailPath || p == outgoingEmailPath || p == outgoingEmailTestPath || p == setupLinkEmailPath || isWebhooksPath(p)
}

// alertsPostFields are the keys each of their POSTs takes; the webhook test
// takes none.
func alertsPostFields(p string) []wizardField {
	if isWebhooksPath(p) {
		return webhookPostFields(p)
	}
	switch p {
	case alertsPath:
		return alertsFields
	case alertLimitsPath:
		return alertLimitsFields
	case alertEmailPath:
		return alertEmailFields
	case spaceMailPath:
		return spaceMailFields
	case cronMailPath:
		return cronMailFields
	case resetMailPath:
		return resetMailFields
	case outgoingEmailPath:
		return outgoingEmailFields
	case outgoingEmailTestPath:
		return outgoingEmailTestFields
	case setupLinkEmailPath:
		return setupLinkEmailFields
	}
	return nil
}

func allowedAlertsMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && isAlertsPath(r.URL.Path)
}

// alertsFields are each POST's keys for prepareStrictJSON; the test takes
// an empty object.
var alertsFields = []wizardField{{name: "enabled", flag: true}, {name: "webhook"}, {name: "expected_revision", whole: true}}

const (
	alertsUnavailable = "This panel was started without a place to keep alerts, so they cannot be shown, saved or sent. Restart Sifruno; if it keeps happening, check the Sifruno service log."
	alertsAdminOnly   = "Only an admin of this server can see and change alerts, so nothing was shown or changed. Sign in as an admin, then try again."
	alertsStale       = "Someone saved the alert settings after this page loaded them, so nothing was changed. Reload to see what is saved now, then make your change again."
	alertsUnwritable  = "The alert settings could not be saved: the panel could not write the file that keeps them. Nothing was changed. Check that the server has free disk space, then save again."
	alertsNoWebhook   = "There is no address to send alerts to, so no test was sent. Enter a webhook address under Send alerts to, save it, then send a test."
)

// alertsUnreadable is the answer when the file is damaged; its path goes
// under Technical details (only an admin reaches these routes).
func alertsUnreadable(store *alerts.Store, err error, saving bool) error {
	outcome := "Nothing was changed"
	if saving {
		outcome = "Nothing was saved, so the damaged file is kept for you to look at"
	}
	return huma.Error503ServiceUnavailable("The alert settings could not be read: the file that keeps them is damaged, so no checks run and no alerts are sent. "+outcome+". Move the file named under Technical details out of the way, then set alerts up again.", errors.New(store.Path()+": "+err.Error()))
}

// alertsAdmin refuses anyone but an admin's own session; the customer
// table already did, so this is the second lock.
func alertsAdmin(ctx context.Context) error {
	if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
		return huma.Error403Forbidden(alertsAdminOnly)
	}
	return nil
}

func registerAlerts(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-alerts", Method: http.MethodGet, Path: alertsPath, SkipValidateParams: true,
		Summary:     "What needs attention, and where alerts go",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). Every 5 minutes the server checks for volumes at least 85% full, websites using at least 80% of their disk limit or of their plan's traffic (an admin may set other limits: /alerts/limits), certificates ending within 14 days, failed website backups, hosting accounts that need a check, a failed last restore test, and whether OpenLiteSpeed, MariaDB, the Panel helper (sifruno-broker), PowerDNS or Stalwart has stopped. The webhook address is never answered: only whether one is set and its host name."},
		func(ctx context.Context, _ *struct{}) (*alertsOutput, error) {
			if o.Alerts == nil {
				return nil, huma.Error503ServiceUnavailable(alertsUnavailable)
			}
			if err := alertsAdmin(ctx); err != nil {
				return nil, err
			}
			r, err := o.Alerts.Store().Read()
			if err != nil {
				return nil, alertsUnreadable(o.Alerts.Store(), err, false)
			}
			return answer(o, r), nil
		})

	huma.Register(a, huma.Operation{OperationID: "save-alerts", Method: http.MethodPost, Path: alertsPath, MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Turn alerts on or off, and set where they go",
		Description: "An admin's own session only, with Origin and the CSRF header (a customer's, or an admin's viewing as a customer: 403; an API token: 403). Takes enabled, expected_revision and, to change the address, webhook: an absolute https:// address of at most 2048 bytes with no user name or password, or an empty string to remove it (422 otherwise). A newer saved setting is kept (409)."},
		func(ctx context.Context, in *alertsInput) (*alertsOutput, error) {
			if o.Alerts == nil {
				return nil, huma.Error503ServiceUnavailable(alertsUnavailable)
			}
			if err := alertsAdmin(ctx); err != nil {
				return nil, err
			}
			if in.Body.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity("The save did not say which saved settings it replaces, so nothing was saved. Reload the page, then save again.")
			}
			if in.Body.Enabled == nil {
				return nil, huma.Error422UnprocessableEntity("The save did not say whether alerts are on or off, so nothing was saved. Reload the page, then save again.")
			}
			r, err := o.Alerts.Store().SaveSettings(*in.Body.Enabled, in.Body.Webhook, *in.Body.ExpectedRevision)
			switch {
			case errors.Is(err, alerts.ErrWebhook):
				return nil, huma.Error422UnprocessableEntity("The webhook address was not saved: "+alerts.ErrWebhook.Error()+". Nothing was saved. Copy the address again from the tool that gave it, then save again.", &huma.ErrorDetail{Location: "body.webhook", Message: "alerts: the address failed the shape check"})
			case errors.Is(err, alerts.ErrStale):
				return nil, huma.Error409Conflict(alertsStale)
			case errors.Is(err, alerts.ErrUnreadable):
				return nil, alertsUnreadable(o.Alerts.Store(), err, true)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(alertsUnwritable, errors.New("alerts: "+err.Error()))
			}
			return answer(o, r), nil
		})

	huma.Register(a, huma.Operation{OperationID: "send-test-alert", Method: http.MethodPost, Path: alertsTestPath, MaxBodyBytes: 1024, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Send a test alert to the saved address",
		Description: "An admin's own session only, with Origin and the CSRF header; the body is an empty JSON object. Sends a message marked as a test to the saved address now, whether alerts are on or off, and answers the settings with the test as the last delivery (delivered with the receiver's HTTP status, or not and why). No address saved: 422."},
		func(ctx context.Context, _ *struct{}) (*alertsOutput, error) {
			if o.Alerts == nil {
				return nil, huma.Error503ServiceUnavailable(alertsUnavailable)
			}
			if err := alertsAdmin(ctx); err != nil {
				return nil, err
			}
			_, err := o.Alerts.SendTest(ctx)
			switch {
			case errors.Is(err, alerts.ErrNoWebhook):
				return nil, huma.Error422UnprocessableEntity(alertsNoWebhook)
			case errors.Is(err, alerts.ErrUnreadable):
				return nil, alertsUnreadable(o.Alerts.Store(), err, false)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable("The test alert was sent, but its result could not be kept: the panel could not write the file that keeps alerts. Check that the server has free disk space, then send a test again.", errors.New("alerts: "+err.Error()))
			}
			r, err := o.Alerts.Store().Read()
			if err != nil {
				return nil, alertsUnreadable(o.Alerts.Store(), err, false)
			}
			if r.LastDelivery != nil && !r.LastDelivery.Delivered {
				noteActivityVariant(ctx, "not-sent")
			}
			return answer(o, r), nil
		})
}

func answer(o Options, r alerts.Record) *alertsOutput {
	out := &alertsOutput{Body: alertsBody(r)}
	out.Body.EmailOn = o.Alerts.EmailOn()
	return out
}

func alertsBody(r alerts.Record) Alerts {
	out := Alerts{Enabled: r.Enabled, WebhookSet: r.Webhook != "", WebhookHost: r.WebhookHost(), Findings: r.Current, LastDelivery: r.LastDelivery, Revision: r.Revision}
	if out.Findings == nil {
		out.Findings = []alerts.Finding{}
	}
	if !r.CheckedAt.IsZero() {
		at := r.CheckedAt
		out.CheckedAt = &at
	}
	return out
}
