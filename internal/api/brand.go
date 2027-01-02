package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/brand"
	"sifruno/internal/operator"
)

// The brand customers see in the panel in place of Sifruno's
// (internal/brand). An admin sets the server's on Settings (adminOnly), and a
// reseller its own on its account page, for its own customers. Who sees which
// is decided here, by operator.BrandOwner and never by what a request says:
//
//   - a reseller, the people it added and its customers see the reseller's
//     when it has one, else the server's;
//   - every other customer sees the server's;
//   - an admin's own session keeps Sifruno, and one that views the panel as a
//     customer sees what that customer sees;
//   - the sign-in page shows the server's, because nobody is known there yet.
//
// No answer says whose brand it is. A reseller's customer never learns that
// there is a host behind its reseller, so the host's own contact is withheld
// from it too (host_contact.go), and a reseller's brand that cannot be read is
// an error, not the server's in its place.
//
// An API token is refused on all of them, as on the host's contact; each
// change is in the activity record.

const (
	brandPath       = "/api/v1/brand"
	serverBrandPath = brandPath + "/server"
	myBrandPath     = brandPath + "/mine"
	signInBrandPath = "/api/v1/session/brand"
	resetPath       = "/reset"
)

// maxBrandBody holds the largest logo in base64, and the other fields.
const maxBrandBody = 200 << 10

// Brand is what a customer's page shows.
type Brand struct {
	Name    string `json:"name" doc:"The name customers see in place of Sifruno; empty when no brand is set, and then every field is."`
	Logo    string `json:"logo" doc:"The logo, a PNG in base64; empty when there is none."`
	Support string `json:"support" doc:"Where customers ask for help: an https:// or http:// page, or a mailto: address; empty when not set."`
	Accent  string `json:"accent" doc:"The accent colour as #rrggbb; empty when not set."`
}

// SavedBrand is a brand as the one who sets it reads it.
type SavedBrand struct {
	Brand
	Revision uint64 `json:"revision" doc:"The saved record's revision, which a save names as expected_revision; 0 when never saved."`
}

// BrandBody is a save.
type BrandBody struct {
	Name             string  `json:"name"`
	Support          string  `json:"support"`
	Accent           string  `json:"accent"`
	Logo             *string `json:"logo,omitempty" doc:"A PNG in base64. Left out, the saved logo stays; empty, it is taken away."`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a save over a newer one is refused (409)."`
}

// BrandResetBody takes the brand away.
type BrandResetBody struct {
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a reset over a newer one is refused (409)."`
}

type (
	brandOutput      struct{ Body Brand }
	savedBrandOutput struct{ Body SavedBrand }
	brandInput       struct{ Body BrandBody }
	brandResetInput  struct{ Body BrandResetBody }
)

func isBrandPath(p string) bool { return p == brandPath || strings.HasPrefix(p, brandPath+"/") }

func allowedBrandMutation(r *http.Request) bool {
	switch r.URL.Path {
	case serverBrandPath, serverBrandPath + resetPath, myBrandPath, myBrandPath + resetPath:
		return r.Method == http.MethodPost
	}
	return false
}

var (
	brandFields      = []wizardField{{name: "name"}, {name: "support"}, {name: "accent"}, {name: "logo", optional: true}, {name: "expected_revision", whole: true}}
	brandResetFields = []wizardField{{name: "expected_revision", whole: true}}
)

// brandBody is what a brand POST may carry.
func brandBody(path string) ([]wizardField, int64) {
	if strings.HasSuffix(path, resetPath) {
		return brandResetFields, 4096
	}
	return brandFields, maxBrandBody
}

const (
	brandUnavailable = "This panel was started without a place to keep a brand, so it cannot be shown or saved. Restart Sifruno; if it keeps happening, check the Sifruno service log."
	// brandUnknown is for a customer: it names no one else's file or brand.
	brandUnknown   = "The name and logo of this panel could not be read, so the page shows neither. Your websites are not affected. Reload the page; if it keeps happening, tell whoever hosts your website."
	brandStale     = "Someone saved the brand after you opened this page. Nothing was saved. Reload the page to see what is saved now, then make your change again."
	brandUnwritten = "The brand could not be saved: the panel could not write the file that keeps it. Nothing was changed. Check that the server has free disk space, then save again."
	// A reseller cannot look at the server's disk.
	myBrandUnwritten = "Your brand could not be saved: the panel could not write the file that keeps it. Nothing was changed. Try again in a few minutes; if it keeps happening, tell your host."
	myBrandDamaged   = "Your brand could not be read: the file that keeps it is damaged. Nothing was changed. Tell your host, who can move that file out of the way; then enter your brand again."
)

// effectiveBrand is the brand a login sees; "" is nobody, who sees the
// server's. Without a store nothing can be set.
func effectiveBrand(o Options, login string) (brand.Brand, error) {
	if o.Brands == nil {
		return brand.Brand{}, nil
	}
	if owner := o.Operator.BrandOwner(login); owner.Reseller != "" {
		saved, err := o.Brands.Read(brand.Owner{Reseller: owner.Reseller, Since: owner.Since})
		if err != nil || saved.Set() {
			return saved.Brand, err
		}
	}
	saved, err := o.Brands.Read(brand.Owner{})
	return saved.Brand, err
}

// contactBrand is the brand that stands in for the host's saved name and
// contact when a customer reads them. alone: it stands there by itself. That is
// a reseller's customer whose reseller has a brand, since anything saved would
// name the host behind it. A reseller's own login sees its host.
func contactBrand(o Options, login string) (b brand.Brand, alone bool, err error) {
	if o.Brands == nil {
		return brand.Brand{}, false, nil
	}
	if owner := o.Operator.BrandOwner(login); owner.Reseller != "" && !owner.Own {
		saved, err := o.Brands.Read(brand.Owner{Reseller: owner.Reseller, Since: owner.Since})
		if err != nil || saved.Set() {
			return saved.Brand, true, err
		}
	}
	saved, err := o.Brands.Read(brand.Owner{})
	return saved.Brand, false, err
}

func brandView(b brand.Brand) Brand {
	return Brand{Name: b.Name, Support: b.Support, Accent: b.Accent, Logo: base64.StdEncoding.EncodeToString(b.Logo)}
}

// myBrandOwner admits a reseller's own login to its own brand: not a person it
// added, not a customer that is no reseller. An admin viewing as the reseller
// reads it and changes nothing, as on its customers (operator.askingReseller).
func myBrandOwner(ctx context.Context, o Options, change bool) (brand.Owner, error) {
	p, admitted := requestPrincipal(ctx)
	if !admitted || o.Operator == nil {
		return brand.Owner{}, huma.Error403Forbidden("The panel could not tell who asks, so nothing was done. Sign in again, then try again.")
	}
	if !p.Restricted() {
		return brand.Owner{}, huma.Error403Forbidden("This brand belongs to a reseller's own login. You set the brand of this server on Settings.")
	}
	if change && p.Viewing() {
		return brand.Owner{}, huma.Error403Forbidden("You are viewing the panel as a customer. Nothing was changed: only the reseller changes its own brand.")
	}
	owner := o.Operator.BrandOwner(p.Login)
	switch {
	case !owner.Own:
		return brand.Owner{}, huma.Error403Forbidden("Your login has no customers of its own, so it has no brand of its own. Nothing was changed.")
	case !owner.Main:
		return brand.Owner{}, huma.Error403Forbidden("Only the login that added you can see and change its brand. Ask whoever sent you your setup link.")
	}
	return brand.Owner{Reseller: owner.Reseller, Since: owner.Since}, nil
}

// serverBrandOwner admits an admin's own session.
func serverBrandOwner(ctx context.Context, _ Options, _ bool) (brand.Owner, error) {
	if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
		return brand.Owner{}, huma.Error403Forbidden("Only an admin of this server can see and change its brand, so nothing was done. Sign in as an admin, then try again.")
	}
	return brand.Owner{}, nil
}

// brandError answers a read or save that did not work, to the one who sets
// the brand. Only an admin is told which file is damaged.
func brandError(store *brand.Store, owner brand.Owner, err error) error {
	var field *brand.FieldError
	switch {
	case errors.As(err, &field):
		return huma.Error422UnprocessableEntity(field.Why+" Nothing was saved.", &huma.ErrorDetail{Location: "body." + field.Field, Message: "brand: " + field.Field})
	case errors.Is(err, brand.ErrStale):
		return huma.Error409Conflict(brandStale)
	case errors.Is(err, brand.ErrUnreadable) && owner.Reseller != "":
		return huma.Error503ServiceUnavailable(myBrandDamaged)
	case errors.Is(err, brand.ErrUnreadable):
		return huma.Error503ServiceUnavailable("The brand could not be read: the file that keeps it is damaged, so customers see a page without a name or logo. Nothing was changed. Move the file named under Technical details out of the way, then enter the brand again and save.", errors.New(store.Path(owner)+": "+err.Error()))
	case owner.Reseller != "":
		return huma.Error503ServiceUnavailable(myBrandUnwritten)
	}
	return huma.Error503ServiceUnavailable(brandUnwritten, err)
}

func registerBrand(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-sign-in-brand", Method: http.MethodGet, Path: signInBrandPath, SkipValidateParams: true,
		Summary:     "The brand of the sign-in page",
		Description: "No session needed: the sign-in page asks before anyone is known. Always the server's own brand, whoever asks, so it says nothing of resellers."},
		func(_ context.Context, _ *struct{}) (*brandOutput, error) {
			if o.Brands == nil {
				return &brandOutput{}, nil
			}
			saved, err := o.Brands.Read(brand.Owner{})
			if err != nil {
				return nil, huma.Error503ServiceUnavailable(brandUnknown)
			}
			return &brandOutput{Body: brandView(saved.Brand)}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "get-brand", Method: http.MethodGet, Path: brandPath, SkipValidateParams: true,
		Summary:     "The brand the signed-in person sees",
		Description: "Any signed-in session (no session: 401; an API token: 403). A customer's brand, or the one of the customer an admin views as; empty for an admin's own session, which keeps Sifruno. The answer does not say whose brand it is."},
		func(ctx context.Context, _ *struct{}) (*brandOutput, error) {
			p, admitted := requestPrincipal(ctx)
			if !admitted || !p.Restricted() {
				return &brandOutput{}, nil
			}
			b, err := effectiveBrand(o, p.Login)
			if err != nil {
				return nil, huma.Error503ServiceUnavailable(brandUnknown)
			}
			return &brandOutput{Body: brandView(b)}, nil
		})

	for _, set := range []struct {
		path, name, whose, who string
		owner                  func(context.Context, Options, bool) (brand.Owner, error)
	}{
		{serverBrandPath, "server-brand", "the server's brand, which customers see", "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403).", serverBrandOwner},
		{myBrandPath, "my-brand", "a reseller's own brand, which its customers see", "A reseller's own login only (a person it added, any other customer, an admin's own session, an API token: 403). An admin viewing as the reseller reads it and changes nothing.", myBrandOwner},
	} {
		huma.Register(a, huma.Operation{OperationID: "get-" + set.name, Method: http.MethodGet, Path: set.path, SkipValidateParams: true,
			Summary: "Read " + set.whose, Description: set.who},
			func(ctx context.Context, _ *struct{}) (*savedBrandOutput, error) {
				owner, err := set.owner(ctx, o, false)
				if err != nil {
					return nil, err
				}
				if o.Brands == nil {
					return nil, huma.Error503ServiceUnavailable(brandUnavailable)
				}
				return savedBrand(o.Brands, owner)(o.Brands.Read(owner))
			})
		huma.Register(a, huma.Operation{OperationID: "save-" + set.name, Method: http.MethodPost, Path: set.path, MaxBodyBytes: maxBrandBody, BodyReadTimeout: 30 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
			Summary:     "Save " + set.whose,
			Description: set.who + " With Origin and the CSRF header. Takes the revision it replaces; a newer saved one is kept (409). The name is required: one line, at most 80 bytes, without hidden characters. The support is an http:// or https:// address without a user name, or mailto: and one address. The accent is #rrggbb, at least 3:1 against the panel's light and dark surfaces. The logo is a PNG in base64, at most 128 KB and 16 to 1024 pixels on a side; it is decoded and written anew (422 otherwise). An SVG is never taken."},
			func(ctx context.Context, in *brandInput) (*savedBrandOutput, error) {
				owner, err := set.owner(ctx, o, true)
				if err != nil {
					return nil, err
				}
				if o.Brands == nil {
					return nil, huma.Error503ServiceUnavailable(brandUnavailable)
				}
				if in.Body.ExpectedRevision == nil {
					return nil, huma.Error422UnprocessableEntity("The save did not say which saved brand it replaces, so nothing was saved. Reload the page, then save again.")
				}
				change := brand.Change{Name: in.Body.Name, Support: in.Body.Support, Accent: in.Body.Accent}
				if in.Body.Logo != nil {
					logo, err := base64.StdEncoding.DecodeString(*in.Body.Logo)
					if err != nil {
						return nil, brandError(o.Brands, owner, &brand.FieldError{Field: "logo", Why: "The logo did not arrive whole. Choose the picture again."})
					}
					change.Logo = &logo
				}
				return savedBrand(o.Brands, owner)(o.Brands.Save(owner, change, *in.Body.ExpectedRevision))
			})
		huma.Register(a, huma.Operation{OperationID: "reset-" + set.name, Method: http.MethodPost, Path: set.path + resetPath, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
			Summary: "Take away " + set.whose, Description: set.who + " With Origin and the CSRF header. Takes the revision it replaces (409 when a newer one is saved). Every field and the logo are removed."},
			func(ctx context.Context, in *brandResetInput) (*savedBrandOutput, error) {
				owner, err := set.owner(ctx, o, true)
				if err != nil {
					return nil, err
				}
				if o.Brands == nil {
					return nil, huma.Error503ServiceUnavailable(brandUnavailable)
				}
				if in.Body.ExpectedRevision == nil {
					return nil, huma.Error422UnprocessableEntity("The request did not say which saved brand it takes away, so nothing was changed. Reload the page, then try again.")
				}
				return savedBrand(o.Brands, owner)(o.Brands.Reset(owner, *in.Body.ExpectedRevision))
			})
	}
}

// savedBrand turns what the store answered into the route's answer.
func savedBrand(store *brand.Store, owner brand.Owner) func(brand.Saved, error) (*savedBrandOutput, error) {
	return func(s brand.Saved, err error) (*savedBrandOutput, error) {
		if err != nil {
			return nil, brandError(store, owner, err)
		}
		return &savedBrandOutput{Body: SavedBrand{Brand: brandView(s.Brand), Revision: s.Revision}}, nil
	}
}

// setupLinkSubject is the subject of the email with a login's setup link.
func setupLinkSubject(o Options, link operator.WaitingLink) string {
	if b, err := effectiveBrand(o, link.Username); err == nil && b.Set() {
		return "Set up your " + b.Name + " login"
	}
	return "Set up your website panel login"
}
