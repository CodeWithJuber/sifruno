package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/brand"
	"sifruno/internal/hostcontact"
)

// The host's name and support contact (internal/hostcontact): an admin
// sets it on Settings, and every customer sees it where the panel says
// "your host". Any signed-in session reads it: an admin's, a customer's and
// an admin's viewing as a customer (the customer table: customerOpen). Only
// an admin's own session saves it (adminOnly), with Origin and the CSRF
// header. An API token is refused on both, as on Updates: the route is
// outside the token areas (tokenArea in sites.go), and a billing script
// has no use for it. A brand (brand.go) stands in for what is saved here when a
// customer reads it.

const hostContactPath = "/api/v1/host-contact"

// HostContact is the record as the panel shows it. Revision 0: never saved.
type HostContact struct {
	Name     string `json:"name" doc:"The host's business name, as customers see it; empty when not set."`
	Email    string `json:"email" doc:"The support email address; empty when not set."`
	Phone    string `json:"phone" doc:"The support phone number; empty when not set."`
	URL      string `json:"url" doc:"The support page, an https:// address (from a brand also http://); empty when not set."`
	Revision uint64 `json:"revision" doc:"The saved record's revision, which a save names as expected_revision; 0 when never saved."`
}

// HostContactBody is a save: the whole record, and the revision it
// replaces. An empty field clears it.
type HostContactBody struct {
	Name             string  `json:"name"`
	Email            string  `json:"email"`
	Phone            string  `json:"phone"`
	URL              string  `json:"url"`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a save over a newer one is refused (409)."`
}
type hostContactInput struct{ Body HostContactBody }
type hostContactOutput struct{ Body HostContact }

func isHostContactPath(p string) bool { return p == hostContactPath }

func allowedHostContactMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == hostContactPath
}

// hostContactFields are the save's keys for prepareStrictJSON.
var hostContactFields = []wizardField{{name: "name"}, {name: "email"}, {name: "phone"}, {name: "url"}, {name: "expected_revision", whole: true}}

// hostContactLabels name each field as the Settings page does.
var hostContactLabels = map[string]string{"name": "The business name", "email": "The support email", "phone": "The support phone", "url": "The support page"}

const (
	hostContactUnavailable = "This panel was started without a place to keep the host's details, so they cannot be shown or saved. Restart Sifruno; if it keeps happening, check the Sifruno service log."
	hostContactStale       = "Someone saved the host's details after this page loaded them, so nothing was changed. Reload to see what is saved now, then make your change again."
	hostContactUnwritable  = "The host's details could not be saved: the panel could not write the file that keeps them. Nothing was changed. Check that the server has free disk space, then save again."
)

// hostContactUnreadable is the answer when the file is damaged. Only an
// admin is told where it is.
func hostContactUnreadable(ctx context.Context, store *hostcontact.Store, err error, saving bool) error {
	outcome := "Nothing was changed"
	if saving {
		outcome = "Nothing was saved, so the damaged file is kept for you to look at"
	}
	message := "The host's details could not be read: the file that keeps them is damaged, so customers see \"your host\" without a name or contact. " + outcome + ". Move the file named under Technical details out of the way, then enter the details again and save."
	if !mayNameOthers(ctx) {
		return huma.Error503ServiceUnavailable(message)
	}
	return huma.Error503ServiceUnavailable(message, errors.New(store.Path()+": "+err.Error()))
}

func registerHostContact(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-host-contact", Method: http.MethodGet, Path: hostContactPath, SkipValidateParams: true,
		Summary:     "The host's name and support contact",
		Description: "Any signed-in session: an admin's, a customer's, or an admin's viewing as a customer (no session: 401; an API token: 403). The business that runs this server, as its customers see it: the brand's name and support (/api/v1/brand) stand in for the saved ones, and a reseller's customer whose reseller has a brand reads that alone. An admin's own session reads what is saved. Every field is optional; an empty one is not set."},
		func(ctx context.Context, _ *struct{}) (*hostContactOutput, error) {
			var over brand.Brand
			if p, admitted := requestPrincipal(ctx); admitted && p.Restricted() {
				b, alone, err := contactBrand(o, p.Login)
				if err != nil {
					return nil, huma.Error503ServiceUnavailable(brandUnknown)
				}
				if alone {
					return &hostContactOutput{Body: hostContactBody(hostcontact.Saved{Contact: b.Contact()})}, nil
				}
				over = b
			}
			if o.HostContact == nil {
				return nil, huma.Error503ServiceUnavailable(hostContactUnavailable)
			}
			saved, err := o.HostContact.Read()
			if err != nil {
				return nil, hostContactUnreadable(ctx, o.HostContact, err, false)
			}
			saved.Contact = over.Over(saved.Contact)
			return &hostContactOutput{Body: hostContactBody(saved)}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "save-host-contact", Method: http.MethodPost, Path: hostContactPath, MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Save the host's name and support contact",
		Description: "An admin's own session only, with Origin and the CSRF header (a customer's, or an admin's viewing as a customer: 403; an API token: 403). Takes the whole record and the revision it replaces; a newer saved record is kept (409). Each field: valid UTF-8, no control characters, no space at either end; name at most 80 bytes; email at most 254, one @ and no spaces; phone at most 40, digits, spaces and + - ( ) .; url at most 2048, an absolute https:// address with no user name or password (422 otherwise)."},
		func(ctx context.Context, in *hostContactInput) (*hostContactOutput, error) {
			if o.HostContact == nil {
				return nil, huma.Error503ServiceUnavailable(hostContactUnavailable)
			}
			if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
				return nil, huma.Error403Forbidden("Only an admin of this server can change the host's details, so nothing was saved. Sign in as an admin, then try again.")
			}
			if in.Body.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity("The save did not say which saved details it replaces, so nothing was saved. Reload the page, then save again.")
			}
			c := hostcontact.Contact{Name: in.Body.Name, Email: in.Body.Email, Phone: in.Body.Phone, URL: in.Body.URL}
			saved, err := o.HostContact.Save(c, *in.Body.ExpectedRevision)
			var field *hostcontact.FieldError
			switch {
			case errors.As(err, &field):
				return nil, huma.Error422UnprocessableEntity(hostContactLabels[field.Field]+" "+field.Reason+" Nothing was saved. Correct it, then save again.", &huma.ErrorDetail{Location: "body." + field.Field, Message: "hostcontact: " + field.Error()})
			case errors.Is(err, hostcontact.ErrStale):
				return nil, huma.Error409Conflict(hostContactStale)
			case errors.Is(err, hostcontact.ErrUnreadable):
				return nil, hostContactUnreadable(ctx, o.HostContact, err, true)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(hostContactUnwritable, errors.New("hostcontact: "+err.Error()))
			}
			return &hostContactOutput{Body: hostContactBody(saved)}, nil
		})
}

func hostContactBody(s hostcontact.Saved) HostContact {
	return HostContact{Name: s.Name, Email: s.Email, Phone: s.Phone, URL: s.URL, Revision: s.Revision}
}
