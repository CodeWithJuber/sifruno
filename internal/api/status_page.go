package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/statuspage"
)

// The status page (internal/statuspage): an admin turns it on and writes its
// messages on Settings through these routes, each of them an admin's own
// session's alone (adminOnly), with Origin and the CSRF header for a change.
// An API token is refused on all of them: they are outside the token areas
// (tokenArea in sites.go).

const (
	statusPagePath         = "/api/v1/status-page"
	statusPageSettingsPath = statusPagePath + "/settings"
	statusPageMessagesPath = statusPagePath + "/messages"
	statusPageUpdatePath   = statusPageMessagesPath + "/update"
	statusPageClosePath    = statusPageMessagesPath + "/close"
	statusPageRemovePath   = statusPageMessagesPath + "/remove"
)

// maxStatusPageBody holds the longest message with every letter written as a
// JSON escape.
const maxStatusPageBody = 16 << 10

// isStatusPagePath is the settings' routes, not the page's own address:
// while the page is off that one must not differ from an unknown one.
func isStatusPagePath(p string) bool { return strings.HasPrefix(p, statusPagePath+"/") }

// statusPageFields are each change's keys for prepareStrictJSONWithin.
var statusPageFields = map[string][]wizardField{
	statusPageSettingsPath: {{name: "enabled", flag: true}, {name: "expected_revision", whole: true}},
	statusPageMessagesPath: {{name: "kind"}, {name: "text"}, {name: "starts", optional: true}, {name: "ends", optional: true}, {name: "expected_revision", whole: true}},
	statusPageUpdatePath:   {{name: "id"}, {name: "text"}, {name: "ends", optional: true}, {name: "expected_revision", whole: true}},
	statusPageClosePath:    {{name: "id"}, {name: "text", optional: true}, {name: "expected_revision", whole: true}},
	statusPageRemovePath:   {{name: "id"}, {name: "expected_revision", whole: true}},
}

func allowedStatusPageMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && statusPageFields[r.URL.Path] != nil
}

// StatusPageSettings is the status page as Settings shows it.
type StatusPageSettings struct {
	Enabled  bool   `json:"enabled" doc:"Whether anyone can open the page."`
	Revision uint64 `json:"revision" doc:"The saved revision, which a change names as expected_revision; 0 when nothing was ever saved."`
	statuspage.View
}
type statusPageOutput struct{ Body StatusPageSettings }

// StatusPageSwitchBody turns the page on or off.
type StatusPageSwitchBody struct {
	Enabled          *bool   `json:"enabled"`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision last read; a change over a newer one is refused (409)."`
}

// StatusPageMessageBody writes a message.
type StatusPageMessageBody struct {
	Kind             string  `json:"kind" doc:"problem or maintenance."`
	Text             string  `json:"text" doc:"At most 1000 letters, shown as text, never as markup."`
	Starts           string  `json:"starts,omitempty" doc:"When the maintenance starts, RFC 3339; left out for a problem."`
	Ends             string  `json:"ends,omitempty" doc:"When the maintenance ends, RFC 3339, in the future and at most a year ahead; left out for a problem."`
	ExpectedRevision *uint64 `json:"expected_revision"`
}

// StatusPageChangeBody updates, closes or removes a message.
type StatusPageChangeBody struct {
	ID               string  `json:"id"`
	Text             string  `json:"text,omitempty" doc:"The update. To close a message it may be left out."`
	Ends             string  `json:"ends,omitempty" doc:"Another end for maintenance, RFC 3339; left out: it stays."`
	ExpectedRevision *uint64 `json:"expected_revision"`
}

const (
	statusPageUnavailable = "This panel cannot keep a status page, so there is none and nothing changed. Restart Sifruno so it opens its state folder (status-page) again; if that does not help, check the Sifruno service log (journalctl -u sifruno)."
	statusPageAdminsOnly  = "Only an admin of this server can see these settings or change the status page, so nothing was changed. Sign in as an admin, then try again."
	statusPageIncomplete  = "The change did not say what it changes and which state of the page it saw, so nothing changed. Reload the page, then try again."
	statusPageStale       = "Another admin changed the status page after this page loaded it, so your change was not saved. Load what is saved now, then make your change again."
	statusPageGone        = "This message is no longer on the status page: another admin removed it, or it was closed more than 7 days ago. Nothing changed. Load what is saved now."
	statusPageClosed      = "This message is closed, so it takes no more updates. Nothing changed. Write a new message instead."
	statusPageUnreadable  = "The status page could not be read: the file that keeps it is damaged, so visitors see no page. Nothing was changed. Move the file named under Technical details out of the way, then set the page up again."
	statusPageUnwritable  = "The change could not be saved: the panel could not write the file that keeps the status page. Nothing changed. Check that the server has free disk space, then try again."
	statusPageTime        = "A time of the maintenance was not a date and time the panel knows. Nothing changed. Choose it again, then save."
)

func statusPageProblem(page *statuspage.Page, err error) error {
	var field *statuspage.FieldError
	switch {
	case errors.As(err, &field):
		return huma.Error422UnprocessableEntity(field.Why+" Nothing changed.", &huma.ErrorDetail{Location: "body." + field.Field, Message: "statuspage: " + field.Field})
	case errors.Is(err, statuspage.ErrStale):
		return huma.Error409Conflict(statusPageStale)
	case errors.Is(err, statuspage.ErrNotFound):
		return huma.Error404NotFound(statusPageGone)
	case errors.Is(err, statuspage.ErrClosed):
		return huma.Error409Conflict(statusPageClosed)
	case errors.Is(err, statuspage.ErrUnreadable):
		return huma.Error503ServiceUnavailable(statusPageUnreadable, errors.New(page.Path()+": "+err.Error()))
	}
	return huma.Error503ServiceUnavailable(statusPageUnwritable, err)
}

// statusPageTimeIn reads a time a change names; empty is the zero time.
func statusPageTimeIn(field, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	at, err := time.Parse(time.RFC3339, value)
	if err != nil || at.IsZero() {
		return time.Time{}, huma.Error422UnprocessableEntity(statusPageTime, &huma.ErrorDetail{Location: "body." + field, Message: field + " is not RFC 3339"})
	}
	return at, nil
}

func registerStatusPage(a huma.API, o Options) {
	// answer is the page after a change, or as it is.
	answer := func() (*statusPageOutput, error) {
		view, enabled, revision, err := o.StatusPage.Admin()
		if err != nil {
			return nil, statusPageProblem(o.StatusPage, err)
		}
		return &statusPageOutput{Body: StatusPageSettings{Enabled: enabled, Revision: revision, View: view}}, nil
	}
	// admitted is the second lock behind the gate's customer table.
	admitted := func(ctx context.Context) error {
		if o.StatusPage == nil {
			return huma.Error503ServiceUnavailable(statusPageUnavailable)
		}
		if p, ok := requestPrincipal(ctx); !ok || p.Restricted() {
			return huma.Error403Forbidden(statusPageAdminsOnly)
		}
		return nil
	}
	change := func(ctx context.Context, revision *uint64, variant string, do func(expected uint64) error) (*statusPageOutput, error) {
		if err := admitted(ctx); err != nil {
			return nil, err
		}
		if revision == nil {
			return nil, huma.Error422UnprocessableEntity(statusPageIncomplete)
		}
		if variant != "" {
			noteActivityVariant(ctx, variant)
		}
		if err := do(*revision); err != nil {
			var answered huma.StatusError
			if errors.As(err, &answered) {
				return nil, err
			}
			return nil, statusPageProblem(o.StatusPage, err)
		}
		return answer()
	}
	post := func(id, path, summary, description string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodPost, Path: path, MaxBodyBytes: maxStatusPageBody, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
			Summary: summary, Description: "An admin's own session only, with Origin and the CSRF header (a customer's, or an admin's viewing as a customer: 403; an API token: 403). " + description}
	}

	huma.Register(a, huma.Operation{OperationID: "get-status-page-settings", Method: http.MethodGet, Path: statusPageSettingsPath, SkipValidateParams: true,
		Summary:     "The status page as its settings show it",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). The switch, the messages with the ids a change names, and, while the page is on, what it says of each group of services."},
		func(ctx context.Context, _ *struct{}) (*statusPageOutput, error) {
			if err := admitted(ctx); err != nil {
				return nil, err
			}
			return answer()
		})

	huma.Register(a, post("save-status-page", statusPageSettingsPath, "Turn the status page on or off",
		"While it is off its address answers as one that does not exist, and the services are not looked at for it."),
		func(ctx context.Context, in *struct{ Body StatusPageSwitchBody }) (*statusPageOutput, error) {
			if in.Body.Enabled == nil {
				return change(ctx, nil, "", nil)
			}
			variant := "off"
			if *in.Body.Enabled {
				variant = "on"
			}
			return change(ctx, in.Body.ExpectedRevision, variant, func(expected uint64) error {
				return o.StatusPage.SetEnabled(*in.Body.Enabled, expected)
			})
		})

	huma.Register(a, post("write-status-message", statusPageMessagesPath, "Write a message on the status page",
		"About a problem, or planned maintenance with its start and end. At most 1000 letters and 5 messages that are not closed."),
		func(ctx context.Context, in *struct{ Body StatusPageMessageBody }) (*statusPageOutput, error) {
			return change(ctx, in.Body.ExpectedRevision, in.Body.Kind, func(expected uint64) error {
				starts, err := statusPageTimeIn("starts", in.Body.Starts)
				if err != nil {
					return err
				}
				ends, err := statusPageTimeIn("ends", in.Body.Ends)
				if err != nil {
					return err
				}
				return o.StatusPage.Write(in.Body.Kind, in.Body.Text, starts, ends, expected)
			})
		})

	huma.Register(a, post("update-status-message", statusPageUpdatePath, "Add an update to a message on the status page",
		"The message keeps its earlier texts. Maintenance can get another end."),
		func(ctx context.Context, in *struct{ Body StatusPageChangeBody }) (*statusPageOutput, error) {
			return change(ctx, in.Body.ExpectedRevision, "", func(expected uint64) error {
				ends, err := statusPageTimeIn("ends", in.Body.Ends)
				if err != nil {
					return err
				}
				return o.StatusPage.Update(in.Body.ID, in.Body.Text, ends, expected)
			})
		})

	huma.Register(a, post("close-status-message", statusPageClosePath, "Close a message on the status page",
		"With a last text when one is given. The page shows it for 7 more days."),
		func(ctx context.Context, in *struct{ Body StatusPageChangeBody }) (*statusPageOutput, error) {
			return change(ctx, in.Body.ExpectedRevision, "", func(expected uint64) error {
				return o.StatusPage.Close(in.Body.ID, in.Body.Text, expected)
			})
		})

	huma.Register(a, post("remove-status-message", statusPageRemovePath, "Remove a message from the status page",
		"At once and for good, closed or not."),
		func(ctx context.Context, in *struct{ Body StatusPageChangeBody }) (*statusPageOutput, error) {
			return change(ctx, in.Body.ExpectedRevision, "", func(expected uint64) error {
				return o.StatusPage.Remove(in.Body.ID, expected)
			})
		})
}
