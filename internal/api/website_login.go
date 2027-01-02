package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/operator"
)

// The customer login a billing system's client signs in with, for the
// WHMCS client area (integrations/whmcs). The operator package keeps the
// rules (operator.EnsureWebsiteLogin); this is the website's route. Only an
// API token may use it, because the login remembers the token that made
// it: an admin makes customer logins under Customers. A customer cannot use
// it (customer_routes.go).

type websiteLoginBody struct {
	Username string `json:"username" maxLength:"32" doc:"The login's username: 3 to 32 lowercase letters, digits, dots, dashes or underscores, starting with a letter."`
	Name     string `json:"name,omitempty" maxLength:"100" doc:"Who the customer is, kept only when the login is made."`
	Email    string `json:"email,omitempty" maxLength:"254" doc:"How to reach the customer, kept only when the login is made. The panel sends it nothing."`
}
type websiteLoginInput struct {
	AccountID string `path:"account_id"`
	Body      websiteLoginBody
}

// WebsiteLogin is the login as the token that made it is told: not who else
// the customer lets sign in (operator.CustomerLogin's people).
type WebsiteLogin struct {
	Username       string     `json:"username"`
	Name           string     `json:"name"`
	Email          string     `json:"email"`
	Websites       []string   `json:"websites"`
	Disabled       bool       `json:"disabled"`
	Setup          string     `json:"setup" doc:"done, pending (the setup link works) or expired."`
	SetupExpiresAt *time.Time `json:"setup_expires_at"`
	CreatedAt      time.Time  `json:"created_at"`
}
type websiteLoginOutput struct{ Body WebsiteLogin }

const (
	websiteLoginTokenOnly  = "Only an API token can make a customer login for a website here. An admin makes one under Customers."
	websiteLoginUsername   = "The username is not one the panel accepts: use 3 to 32 lowercase letters, digits, dots, dashes or underscores, starting with a letter."
	websiteLoginProfile    = "The name or email is not one the panel keeps: a name of at most 100 characters on one line, and an email of the form name@example.com. Correct it on the client's profile, then try again."
	websiteLoginTaken      = "An admin or a customer login made under Customers already uses this username, so the panel did not give it this website. Rename that login, or give the website to it under Customers."
	websiteLoginOtherToken = "This customer login was made by another API token, so this token cannot give it more websites. Give the website to it under Customers, or use the token that made it."
	websiteLoginReseller   = "This customer login belongs to a reseller, who decides which websites it has, so the panel did not give it this one. Give the website to the reseller's own login, or use another username."
	websiteLoginOtherLogin = "A customer login made under Customers or by another API token already has this website, so the panel did not give it to a second one. Take the website off that login under Customers, then try again."
	websiteLoginFull       = "This customer login already has 64 websites, the most one login keeps. Give the website to another login under Customers."
	websiteLoginLimit      = "This panel already has 500 customer logins, the most it keeps. Remove one that is no longer used under Customers, then try again."
)

func registerWebsiteLogin(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "ensure-website-customer-login", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/customer-login",
		Summary:      "Make sure a customer login has this website",
		Description:  "Makes the login, waiting for setup, if it does not exist; adds the website if the same API token made the login; changes nothing when the login already has it. The website leaves any other login the same token made, as when the billing system gives the service to another client. Never answers a setup link: the website's sign-in link gives one to the client. API tokens only. 409 when the username is an admin's or a login made under Customers, another token made the login, the login belongs to a reseller, or a login made under Customers or by another token has the website.",
		MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
	}, func(ctx context.Context, in *websiteLoginInput) (*websiteLoginOutput, error) {
		p, _ := requestPrincipal(ctx)
		if p.TokenID == "" {
			return nil, huma.Error403Forbidden(websiteLoginTokenOnly)
		}
		site, _, err := findWebsite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if site.State == partlyDeleted {
			return nil, huma.Error409Conflict(websitePartly)
		}
		if o.Operator == nil {
			return nil, huma.Error503ServiceUnavailable("The panel runs without operator logins, so it cannot make a customer login.")
		}
		if had, _ := o.Operator.CustomerState(in.Body.Username); had {
			noteUnchanged(ctx) // the website goes to a login it has
		}
		login, err := o.Operator.EnsureWebsiteLogin(p.TokenID, site.AccountID, in.Body.Username, in.Body.Name, in.Body.Email)
		noteActivityMinter(ctx)
		if err != nil {
			return nil, websiteLoginError(err)
		}
		noteActivityID(ctx, "username", login.Username)
		return &websiteLoginOutput{Body: WebsiteLogin{Username: login.Username, Name: login.Name, Email: login.Email, Websites: login.Websites, Disabled: login.Disabled,
			Setup: login.Setup, SetupExpiresAt: login.SetupExpiresAt, CreatedAt: login.CreatedAt}}, nil
	})
}

func websiteLoginError(err error) error {
	for _, known := range []struct {
		err    error
		status int
		words  string
	}{
		{operator.ErrLoginUsernameInvalid, 422, websiteLoginUsername},
		{operator.ErrLoginProfileInvalid, 422, websiteLoginProfile},
		{operator.ErrLoginUsernameTaken, 409, websiteLoginTaken},
		{operator.ErrLoginOtherToken, 409, websiteLoginOtherToken},
		{operator.ErrLoginUnderReseller, 409, websiteLoginReseller},
		{operator.ErrWebsiteOtherLogin, 409, websiteLoginOtherLogin},
		{operator.ErrLoginFull, 409, websiteLoginFull},
		{operator.ErrCustomerLimit, 409, websiteLoginLimit},
	} {
		if errors.Is(err, known.err) {
			return huma.NewError(known.status, known.words, err)
		}
	}
	return huma.Error503ServiceUnavailable("The panel could not save the customer login right now, so nothing changed. Try again in a minute.", err)
}
