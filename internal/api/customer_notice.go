package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/customernotice"
)

// The notice an admin writes to every customer (internal/customernotice):
// each customer reads it in its own panel while it is shown. Any signed-in
// session reads it: a customer's, an admin's viewing as one, which see only
// a notice that is shown now and never who wrote it, and an admin's own,
// which also sees one that has ended. Only an admin's own session saves it
// (adminOnly), with Origin and the CSRF header. An API token is refused on
// both: the route is outside the token areas (tokenArea in sites.go).

const customerNoticePath = "/api/v1/customer-notice"

// maxNoticeBody holds the longest notice with every letter written as a JSON
// escape.
const maxNoticeBody = 16 << 10

// CustomerNotice is the notice as its reader may see it.
type CustomerNotice struct {
	Text      string `json:"text" doc:"The notice: text, never markup, with its line breaks. Empty: there is none. A customer never gets one that has ended."`
	Until     string `json:"until" doc:"When customers stop seeing it, RFC 3339; empty: when an admin takes it down."`
	Shown     bool   `json:"shown" doc:"Whether customers see it now. False with a text: it has ended."`
	ChangedAt string `json:"changed_at,omitempty" doc:"When it was written, RFC 3339. Left out when there is none."`
	ChangedBy string `json:"changed_by,omitempty" doc:"The admin who wrote it, for an admin only. Left out when that was done with the server's access key, which names nobody."`
	Revision  uint64 `json:"revision" doc:"The saved notice's revision, which a save names as expected_revision; 0 when none was ever saved, and always 0 for a customer."`
}

// CustomerNoticeBody writes the notice, or takes it down.
type CustomerNoticeBody struct {
	Text             *string `json:"text" doc:"The whole notice. Empty takes it down."`
	Until            string  `json:"until" doc:"When it ends, RFC 3339, in the future and at most a year ahead; empty: when an admin takes it down."`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a save over a newer one is refused (409)."`
}
type customerNoticeInput struct{ Body CustomerNoticeBody }
type customerNoticeOutput struct{ Body CustomerNotice }

func isCustomerNoticePath(p string) bool { return p == customerNoticePath }

func allowedCustomerNoticeMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == customerNoticePath
}

// customerNoticeFields are the save's keys for prepareStrictJSONWithin.
var customerNoticeFields = []wizardField{{name: "text"}, {name: "until"}, {name: "expected_revision", whole: true}}

const (
	customerNoticeUnavailable = "This panel cannot keep a notice to customers, so there is none to show and nothing changed. Restart Sifruno so it opens its state folder (customer-notice) again; if that does not help, check the Sifruno service log (journalctl -u sifruno)."
	customerNoticeIncomplete  = "The save did not say what the notice is and which one it replaces, so nothing changed. Reload the page, then save again."
	customerNoticeStale       = "Another admin changed the notice after this page loaded it, so yours was not saved. Load what is saved now, then make your change again."
	customerNoticeUnreadable  = "The notice to customers could not be read: the file that keeps it is damaged, so customers see none. Nothing was changed. Move the file named under Technical details out of the way, then write the notice again."
	customerNoticeUnwritable  = "The notice could not be saved: the panel could not write the file that keeps it. Nothing changed. Check that the server has free disk space, then save again."
	customerNoticeUntil       = "The time the notice ends was not a date and time the panel knows. Nothing changed. Choose how long it stays, then save again."
)

// noticeProblem is the answer to a notice that could not be read or saved.
// Only an admin is told where the file is.
func noticeProblem(ctx context.Context, store *customernotice.Store, err error) error {
	var field *customernotice.FieldError
	switch {
	case errors.As(err, &field):
		return huma.Error422UnprocessableEntity(field.Why+" Nothing changed.", &huma.ErrorDetail{Location: "body." + field.Field, Message: "customernotice: " + field.Field})
	case errors.Is(err, customernotice.ErrStale):
		return huma.Error409Conflict(customerNoticeStale)
	case errors.Is(err, customernotice.ErrUnreadable) && !mayNameOthers(ctx):
		return huma.Error503ServiceUnavailable("The notice of your host could not be read. Nothing else is affected.")
	case errors.Is(err, customernotice.ErrUnreadable):
		return huma.Error503ServiceUnavailable(customerNoticeUnreadable, errors.New(store.Path()+": "+err.Error()))
	}
	return huma.Error503ServiceUnavailable(customerNoticeUnwritable, err)
}

func registerCustomerNotice(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-customer-notice", Method: http.MethodGet, Path: customerNoticePath, SkipValidateParams: true,
		Summary:     "The notice to every customer",
		Description: "Any signed-in session: a customer's and an admin's viewing as one get the notice only while it is shown; an admin's own also gets one that has ended, and who wrote it (no session: 401; an API token: 403)."},
		func(ctx context.Context, _ *struct{}) (*customerNoticeOutput, error) {
			if o.CustomerNotice == nil {
				return nil, huma.Error503ServiceUnavailable(customerNoticeUnavailable)
			}
			saved, err := o.CustomerNotice.Read()
			if err != nil {
				return nil, noticeProblem(ctx, o.CustomerNotice, err)
			}
			return &customerNoticeOutput{Body: noticeFor(saved, mayNameOthers(ctx), time.Now())}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "save-customer-notice", Method: http.MethodPost, Path: customerNoticePath, MaxBodyBytes: maxNoticeBody, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Write the notice to every customer, or take it down",
		Description: "An admin's own session only, with Origin and the CSRF header (a customer's, or an admin's viewing as a customer: 403; an API token: 403). Takes the whole notice, at most 1000 letters, when it ends, and the revision it replaces; a newer saved notice is kept (409). An empty text takes it down."},
		func(ctx context.Context, in *customerNoticeInput) (*customerNoticeOutput, error) {
			if o.CustomerNotice == nil {
				return nil, huma.Error503ServiceUnavailable(customerNoticeUnavailable)
			}
			p, admitted := requestPrincipal(ctx)
			if !admitted || p.Restricted() {
				return nil, huma.Error403Forbidden("Only an admin of this server can write to its customers, so nothing was saved. Sign in as an admin, then try again.")
			}
			if in.Body.Text == nil || in.Body.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity(customerNoticeIncomplete)
			}
			var until time.Time
			if in.Body.Until != "" {
				var err error
				if until, err = time.Parse(time.RFC3339, in.Body.Until); err != nil {
					return nil, huma.Error422UnprocessableEntity(customerNoticeUntil, &huma.ErrorDetail{Location: "body.until", Message: "until is not RFC 3339"})
				}
				// The store reads the zero time as "no end".
				if until.IsZero() {
					return nil, huma.Error422UnprocessableEntity(customerNoticeUntil, &huma.ErrorDetail{Location: "body.until", Message: "until is the zero time"})
				}
			}
			now := time.Now()
			saved, err := o.CustomerNotice.Save(*in.Body.Text, until, p.Admin, *in.Body.ExpectedRevision, now)
			if err != nil {
				return nil, noticeProblem(ctx, o.CustomerNotice, err)
			}
			return &customerNoticeOutput{Body: noticeFor(saved, true, now)}, nil
		})
}

// noticeFor is the notice as an admin sees it, or as a customer does: then
// one that is not shown is no notice at all.
func noticeFor(n customernotice.Notice, admin bool, now time.Time) CustomerNotice {
	shown := n.Shown(now)
	if !admin && !shown {
		return CustomerNotice{}
	}
	out := CustomerNotice{Text: n.Text, Shown: shown}
	if n.Text != "" {
		out.ChangedAt = n.ChangedAt.UTC().Format(time.RFC3339)
	}
	if !n.Until.IsZero() {
		out.Until = n.Until.UTC().Format(time.RFC3339)
	}
	if admin {
		out.Revision = n.Revision
		if n.Text != "" {
			out.ChangedBy = n.By
		}
	}
	return out
}
