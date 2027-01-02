package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/webhooks"
)

// The settings of the event webhooks (internal/webhooks): up to five
// addresses of an admin's other programs, and how the last messages to them
// went. Where the events come from is in webhook_events.go.
//
// Only an admin's own session reads or changes them, as for the alerts: the
// list names customers and websites, and the addresses and secrets let
// somebody speak for the panel. A customer's session and an admin's viewing as
// a customer are refused (the customer table: adminOnly), and so is an API
// token (outside the token areas, tokenArea in sites.go). No answer holds an
// address, only its host name; a secret is in the answer that made it and in
// no other.

const (
	webhooksPath   = "/api/v1/webhooks"
	webhookOnePath = webhooksPath + "/{webhook_id}"
)

// Webhooks is what Settings shows.
type Webhooks struct {
	Webhooks   []Webhook         `json:"webhooks"`
	Most       int               `json:"most" doc:"How many addresses there can be."`
	MostWaits  int               `json:"most_waiting" doc:"How many events can wait for one address; one more drops the oldest."`
	Events     []string          `json:"events" doc:"The events that can be ticked."`
	Deliveries []WebhookDelivery `json:"deliveries" doc:"The newest 50 messages, sent and waiting, newest first."`
	QueueSaved bool              `json:"queue_saved" doc:"False while the waiting events could not be written to the disk: they are sent, but lost if the panel stops."`
	Revision   uint64            `json:"revision" doc:"The settings' revision, which a change names as expected_revision; 0 when never saved."`
	Secret     string            `json:"secret" doc:"The signing secret, only in the answer that made it: of an address just added, or of a secret just replaced. Empty otherwise."`
}

// Webhook is one address.
type Webhook struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Host           string     `json:"host" doc:"The address's host name. The address itself is never answered."`
	Events         []string   `json:"events"`
	On             bool       `json:"on"`
	SecretAt       time.Time  `json:"secret_at" doc:"When the secret was made."`
	OldSecretUntil *time.Time `json:"old_secret_until" doc:"Until when messages are signed with the replaced secret too; null when none is. Of several replaced in 24 hours, when the first ends."`
	Waiting        int        `json:"waiting" doc:"How many events wait to be sent or sent again."`
	FailingSince   *time.Time `json:"failing_since" doc:"The first failed try since a message last arrived; null when the last one did or none was sent."`
	Dropped        uint64     `json:"dropped" doc:"How many waiting events were thrown away because too many waited, since the address was last changed."`
	DroppedAt      *time.Time `json:"dropped_at"`
}

// WebhookDelivery is one message to one address.
type WebhookDelivery struct {
	ID        string     `json:"id" doc:"The message's webhook-id, the same at every try."`
	WebhookID string     `json:"webhook_id"`
	Event     string     `json:"event" doc:"One of events, or webhook.test."`
	Subject   string     `json:"subject" doc:"The domain or the customer's username it is about; empty for a test."`
	At        time.Time  `json:"at" doc:"When it happened."`
	TriedAt   *time.Time `json:"tried_at" doc:"The last try; null when it was not tried yet."`
	Tries     int        `json:"tries"`
	Delivered bool       `json:"delivered"`
	Status    int        `json:"status" doc:"The receiver's HTTP status; 0 when none came."`
	Reason    string     `json:"reason" doc:"What the last try did, in the panel's own words."`
	NextTry   *time.Time `json:"next_try" doc:"Null when it is not tried again."`
}

type webhooksOutput struct{ Body Webhooks }

// WebhookBody adds an address or changes one.
type WebhookBody struct {
	Name             string   `json:"name" doc:"1 to 60 characters, for the admin's own list."`
	Address          *string  `json:"address,omitempty" doc:"An https:// address of at most 2048 bytes. Leave the key out of a change to keep the saved one."`
	Events           []string `json:"events" doc:"At least one of the events GET answers."`
	On               *bool    `json:"on"`
	ExpectedRevision *uint64  `json:"expected_revision" doc:"The revision GET answered; a change over a newer one is refused (409)."`
}
type webhookAddInput struct{ Body WebhookBody }
type webhookChangeInput struct {
	WebhookID string `path:"webhook_id"`
	Body      WebhookBody
}

// WebhookRevision is the body of a removal and of a new secret.
type WebhookRevision struct {
	ExpectedRevision *uint64 `json:"expected_revision"`
}
type webhookRevisionInput struct {
	WebhookID string `path:"webhook_id"`
	Body      WebhookRevision
}
type webhookTestInput struct {
	WebhookID string `path:"webhook_id"`
}

func isWebhooksPath(p string) bool {
	return p == webhooksPath || strings.HasPrefix(p, webhooksPath+"/")
}

var webhookFields = []wizardField{{name: "name"}, {name: "address"}, {name: "events", texts: true}, {name: "on", flag: true}, {name: "expected_revision", whole: true}}

// webhookPostFields are the keys each POST takes; a test takes none.
func webhookPostFields(p string) []wizardField {
	rest := strings.TrimPrefix(strings.TrimPrefix(p, webhooksPath), "/")
	_, action, more := strings.Cut(rest, "/")
	switch {
	case !more:
		return webhookFields
	case action == "remove" || action == "secret":
		return []wizardField{{name: "expected_revision", whole: true}}
	}
	return nil
}

const (
	webhooksUnavailable = "This panel was started without a place to keep the addresses of other programs, so nothing can be shown, saved or sent. Restart Sifruno; if it keeps happening, check the Sifruno service log."
	webhooksAdminOnly   = "Only an admin of this server can see and change which programs are told, so nothing was shown or changed. Sign in as an admin, then try again."
	webhooksStale       = "Someone changed these settings after this page loaded them, so nothing was changed. Reload to see what is saved now, then make your change again."
	webhooksNoRevision  = "The change did not say which saved settings it replaces, so nothing was changed. Reload the page, then try again."
	webhooksUnwritable  = "The change could not be saved: the panel could not write the file that keeps these settings. Nothing was changed. Check that the server has free disk space, then try again."
	webhookGone         = "This address is no longer in the list, so nothing was changed. Someone may have removed it. Reload the page to see what is saved now."
	webhooksFull        = "There are 5 addresses already, and that is the most. Nothing was added. Remove one you no longer need, then add this one."
	webhookName         = "Give the address a name of 1 to 60 characters, without line breaks. Nothing was saved."
	webhookEvents       = "Tick at least one event from the list, so that there is something to tell. Nothing was saved."
	webhookNoState      = "The change did not say whether the address is on or off, so nothing was saved. Reload the page, then try again."
)

func webhooksError(o Options, err error) error {
	switch {
	case errors.Is(err, webhooks.ErrUnreadable):
		// Only an admin reaches these routes, so the file's path may be there.
		return huma.Error503ServiceUnavailable("The addresses could not be read: the file that keeps them is damaged, so no program is told of anything. Nothing was changed, and the damaged file is kept for you to look at. Move the file named under Technical details out of the way, then add the addresses again.", errors.New(o.Webhooks.Path()+": "+err.Error()))
	case errors.Is(err, webhooks.ErrStale):
		return huma.Error409Conflict(webhooksStale)
	case errors.Is(err, webhooks.ErrNotFound):
		return huma.Error404NotFound(webhookGone)
	case errors.Is(err, webhooks.ErrFull):
		return huma.Error409Conflict(webhooksFull)
	case errors.Is(err, webhooks.ErrName):
		return huma.Error422UnprocessableEntity(webhookName, &huma.ErrorDetail{Location: "body.name", Message: err.Error()})
	case errors.Is(err, webhooks.ErrEvents):
		return huma.Error422UnprocessableEntity(webhookEvents, &huma.ErrorDetail{Location: "body.events", Message: err.Error()})
	case errors.Is(err, webhooks.ErrAddress):
		return huma.Error422UnprocessableEntity("The address was not saved: "+webhooks.ErrAddress.Error()+". Copy the address again from the program that gave it, then save again.", &huma.ErrorDetail{Location: "body.address", Message: "webhooks: the address failed the shape check"})
	}
	return huma.Error503ServiceUnavailable(webhooksUnwritable, errors.New("webhooks: "+err.Error()))
}

func registerWebhooks(a huma.API, o Options) {
	// allowed is the second lock: the gate and the customer table already
	// refused anyone but an admin's own session.
	allowed := func(ctx context.Context) error {
		if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() || p.TokenID != "" {
			return huma.Error403Forbidden(webhooksAdminOnly)
		}
		if o.Webhooks == nil {
			return huma.Error503ServiceUnavailable(webhooksUnavailable)
		}
		return nil
	}
	answer := func(v webhooks.View, secret string, err error) (*webhooksOutput, error) {
		if err != nil {
			return nil, webhooksError(o, err)
		}
		return &webhooksOutput{Body: webhooksBody(v, secret)}, nil
	}
	post := func(id, path, summary, description string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodPost, Path: path, MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
			Summary: summary, Description: description + " An admin's own session only, with Origin and the CSRF header (a customer's, or an admin's viewing as a customer: 403; an API token: 403)."}
	}
	const stale = " expected_revision is the revision GET answered; over a newer one nothing changes (409)."

	huma.Register(a, huma.Operation{OperationID: "get-webhooks", Method: http.MethodGet, Path: webhooksPath, SkipValidateParams: true,
		Summary:     "Which programs are told of events, and how the last messages went",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). Each message is a signed HTTPS request as the Standard Webhooks specification says; docs/installation.md describes it. An address is never answered, only its host name, and neither is a secret."},
		func(ctx context.Context, _ *struct{}) (*webhooksOutput, error) {
			if err := allowed(ctx); err != nil {
				return nil, err
			}
			v, err := o.Webhooks.View()
			return answer(v, "", err)
		})

	huma.Register(a, post("add-webhook", webhooksPath, "Add a program to tell",
		"Takes name, address, events and on, and answers the list with the new secret, which no later answer holds. At most 5 addresses (409). The address is an absolute https:// one of at most 2048 bytes with no user name or password (422)."+stale),
		func(ctx context.Context, in *webhookAddInput) (*webhooksOutput, error) {
			if err := allowed(ctx); err != nil {
				return nil, err
			}
			b := in.Body
			if err := b.whole(); err != nil {
				return nil, err
			}
			address := ""
			if b.Address != nil {
				address = *b.Address
			}
			v, secret, err := o.Webhooks.Add(b.Name, address, b.Events, *b.On, *b.ExpectedRevision)
			return answer(v, secret, err)
		})

	huma.Register(a, post("change-webhook", webhookOnePath, "Change a program's address, name or events, or turn it on or off",
		"Takes the same as an addition; without address the saved one stays. Turned off, the events that wait for it are thrown away. At a new address those are due at once."+stale),
		func(ctx context.Context, in *webhookChangeInput) (*webhooksOutput, error) {
			if err := allowed(ctx); err != nil {
				return nil, err
			}
			b := in.Body
			if err := b.whole(); err != nil {
				return nil, err
			}
			v, err := o.Webhooks.Change(in.WebhookID, b.Name, b.Address, b.Events, *b.On, *b.ExpectedRevision)
			return answer(v, "", err)
		})

	huma.Register(a, post("remove-webhook", webhookOnePath+"/remove", "Stop telling a program and forget it",
		"Removes the address, its secret, the events that wait for it and its past deliveries."+stale),
		func(ctx context.Context, in *webhookRevisionInput) (*webhooksOutput, error) {
			if err := allowed(ctx); err != nil {
				return nil, err
			}
			if in.Body.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity(webhooksNoRevision)
			}
			v, err := o.Webhooks.Remove(in.WebhookID, *in.Body.ExpectedRevision)
			return answer(v, "", err)
		})

	huma.Register(a, post("replace-webhook-secret", webhookOnePath+"/secret", "Make a new signing secret for a program",
		"Answers the list with the new secret, which no later answer holds. For 24 hours each message is signed with the one before too, so that the program can be given the new one meanwhile."+stale),
		func(ctx context.Context, in *webhookRevisionInput) (*webhooksOutput, error) {
			if err := allowed(ctx); err != nil {
				return nil, err
			}
			if in.Body.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity(webhooksNoRevision)
			}
			v, secret, err := o.Webhooks.ReplaceSecret(in.WebhookID, *in.Body.ExpectedRevision)
			return answer(v, secret, err)
		})

	huma.Register(a, post("send-test-webhook", webhookOnePath+"/test", "Send a test message to a program",
		"The body is an empty JSON object. Sends a message of the type webhook.test now, whether the address is on or off, and answers the list with the test as the newest delivery. It is not tried again."),
		func(ctx context.Context, in *webhookTestInput) (*webhooksOutput, error) {
			if err := allowed(ctx); err != nil {
				return nil, err
			}
			v, delivered, err := o.Webhooks.SendTest(ctx, in.WebhookID)
			if err == nil && !delivered {
				noteActivityVariant(ctx, "not-sent")
			}
			return answer(v, "", err)
		})
}

// whole says what a body misses that no default may stand in for.
func (b WebhookBody) whole() error {
	switch {
	case b.ExpectedRevision == nil:
		return huma.Error422UnprocessableEntity(webhooksNoRevision)
	case b.On == nil:
		return huma.Error422UnprocessableEntity(webhookNoState)
	}
	return nil
}

func webhooksBody(v webhooks.View, secret string) Webhooks {
	at := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	out := Webhooks{Webhooks: []Webhook{}, Most: webhooks.MaxEndpoints, MostWaits: webhooks.MaxWaiting, Events: webhooks.Events, Deliveries: []WebhookDelivery{}, QueueSaved: v.Unsaved == nil, Revision: v.Revision, Secret: secret}
	for _, e := range v.Endpoints {
		out.Webhooks = append(out.Webhooks, Webhook{ID: e.ID, Name: e.Name, Host: e.Host, Events: e.Events, On: e.On, SecretAt: e.SecretAt, OldSecretUntil: at(e.OldSecretUntil),
			Waiting: e.Waiting, FailingSince: at(e.FailingSince), Dropped: e.Dropped, DroppedAt: at(e.DroppedAt)})
	}
	for _, d := range v.Deliveries {
		out.Deliveries = append(out.Deliveries, WebhookDelivery{ID: d.ID, WebhookID: d.EndpointID, Event: d.Type, Subject: d.Subject, At: d.At, TriedAt: at(d.TriedAt),
			Tries: d.Tries, Delivered: d.Delivered, Status: d.Status, Reason: d.Reason, NextTry: at(d.Next)})
	}
	return out
}
