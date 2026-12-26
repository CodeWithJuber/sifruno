package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/operator"
)

// A one-time link that signs a website's customer in to the panel, for the
// WHMCS client area (integrations/whmcs). The operator package makes it and
// opens the session (operator.MintSignInLink); this is only the website's
// route, with the admission of the website changes: an admin session, or
// an API token. A customer cannot use it (customer_routes.go).

type websiteSignInBody struct{}
type websiteSignInInput struct {
	AccountID string `path:"account_id"`
	Body      websiteSignInBody
}
type websiteSignInOutput struct{ Body operator.SignInLink }

const (
	signInNoLogin       = "The panel cannot sign anyone in to this website, because no customer login has it, or the login that has it is turned off or has not finished its setup. Create a customer login for this website under Customers, then try again."
	signInSeveralLogins = "The panel cannot tell who to sign in to this website, because more than one customer login has it. Take the website off all but one customer login under Customers, then try again."
	signInNoAddress     = "The panel does not know the address its customers open it at, so it cannot make a sign-in link. Start the panel with --https-listen and a --panel-host name, then try again."
)

func registerWebsiteSignIn(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "create-website-sign-in-link", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/sign-in-link", DefaultStatus: http.StatusCreated,
		Summary:      "Make a one-time link that signs the website's customer in",
		Description:  "The link opens a normal customer session for the one customer login that has this website, is turned on and has finished setup. For a website of a reseller's customer, an API token's link opens the reseller, who is the billing system's client, and an admin's link opens that customer. It works once and for 60 seconds, and is in this answer only. 409 when no login, or more than one, has the website. Changing the login's password, authenticator or passkeys still needs its current password and a code.",
		MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
	}, func(ctx context.Context, in *websiteSignInInput) (*websiteSignInOutput, error) {
		site, _, err := findWebsite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if site.State == partlyDeleted {
			return nil, huma.Error409Conflict(websitePartly)
		}
		if o.Operator == nil {
			return nil, huma.Error503ServiceUnavailable(signInNoAddress, errors.New("the panel runs without operator logins"))
		}
		p, _ := requestPrincipal(ctx)
		link, err := o.Operator.MintSignInLink(site.AccountID, p.TokenID)
		noteActivityMinter(ctx)
		switch {
		case errors.Is(err, operator.ErrNoCustomerLogin):
			return nil, huma.Error409Conflict(signInNoLogin, errors.New("no_customer_login"))
		case errors.Is(err, operator.ErrSeveralCustomerLogins):
			return nil, huma.Error409Conflict(signInSeveralLogins, errors.New("several_customer_logins"))
		case errors.Is(err, operator.ErrNoPublicAddress):
			return nil, huma.Error503ServiceUnavailable(signInNoAddress, err)
		case err != nil:
			return nil, huma.Error503ServiceUnavailable("The panel could not make the link right now. Try again in a minute.", err)
		}
		return &websiteSignInOutput{Body: link}, nil
	})
}
