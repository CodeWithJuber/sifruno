package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"golang.org/x/net/publicsuffix"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/plans"
	"sifruno/internal/wizard"
)

// Websites a reseller makes (internal/operator/reseller_websites.go). They
// are made by the wizard's own routes, which the customer table opens to a
// login an admin lets make websites. Here is what differs from an admin's:
// the plan is one of the reseller's and it sets no limits of its own, the
// domain may not reach into somebody else's name, the PHP version is one that
// is installed, and the lists say nothing about anybody else.

const allowancePath = "/api/v1/websites/allowance"

// WebsiteAllowance is how many websites the reseller has and may have.
type WebsiteAllowance struct {
	Most   int `json:"most" doc:"How many websites the login may have in all, given or made, before it can make no more."`
	Has    int `json:"has" doc:"How many it has."`
	Making int `json:"making" doc:"How many more are being made for it."`
}
type websiteAllowanceOutput struct{ Body WebsiteAllowance }

// madeFor is the login a restricted request makes websites for, as its jobs
// name it.
func madeFor(p operator.Principal) wizard.For {
	return wizard.For{Login: p.Login, Since: p.Since.UTC().Format(time.RFC3339Nano)}
}

// giveWebsites is how the wizard hands a finished website over
// (wizard.Runner.GiveWith).
func giveWebsites(logins *operator.Manager) wizard.Give {
	return func(f wizard.For, copyOf, accountID string) (string, string, error) {
		if f.Login == "" {
			why, err := logins.GiveCopy(copyOf, accountID)
			return "", why, err
		}
		since, err := time.Parse(time.RFC3339Nano, f.Since)
		if err != nil {
			return wizard.GivenNobody, "The job does not say which login asked for this website. Nobody has it on a list: give it to a customer on the Customers page.", nil
		}
		given, err := logins.GiveWebsite(operator.NewWebsite{Login: f.Login, Since: since, Customer: f.Customer, CopyOf: copyOf}, accountID)
		switch {
		case err != nil:
			return "", "", err
		case given.Customer:
			return wizard.GivenCustomer, "", nil
		case given.Reseller:
			return wizard.GivenReseller, "", nil
		}
		return wizard.GivenNobody, given.Why, nil
	}
}

// fieldRefusal refuses a request over one of its fields, in words for the
// person who typed it.
func fieldRefusal(field, detail string) error {
	return huma.Error422UnprocessableEntity(detail, &huma.ErrorDetail{Location: "body." + field, Message: field + " was refused"})
}

// startWebsite starts the wizard on in, for an admin or for a reseller.
// planRef and customer are what the request said, "" when it did not.
func startWebsite(ctx context.Context, o Options, in wizard.Input, planRef, customer string) (*websiteJobOutput, error) {
	if panelHost(ownHosts(o), in.Domain) {
		return nil, fieldRefusal("domain", panelHostTaken)
	}
	if p, _ := requestPrincipal(ctx); p.Restricted() {
		return startResellerWebsite(ctx, o, p, in, planRef, customer)
	}
	if customer != "" {
		return nil, fieldRefusal("customer", "Only a reseller names a customer here, so no website was started. Leave the customer out, and give the website to one on the Customers page when it is ready.")
	}
	plan, err := planForCreate(o, planRef, &in.QuotaMiB)
	if err != nil {
		return nil, err
	}
	in.Plan = plan
	job, err := o.Wizard.Start(ctx, in, siteActor(ctx))
	if err != nil {
		return nil, wizardError(err)
	}
	return &websiteJobOutput{Body: websiteJobBody{Job: job}}, nil
}

func startResellerWebsite(ctx context.Context, o Options, p operator.Principal, in wizard.Input, planRef, customer string) (*websiteJobOutput, error) {
	switch {
	case p.Viewing():
		return nil, huma.Error403Forbidden("You are viewing the panel as a customer, so no website was started. Go back to your admin view first, then try again.")
	case !p.MakesWebsites():
		return nil, huma.Error403Forbidden("Your login does not make websites, so none was started. Ask your host for a website.")
	case in.Copy != nil && !slices.Contains(p.Makes.Plans, planRef):
		return nil, huma.Error409Conflict(websiteCopyPlan)
	case planRef == "":
		// A limit of its own is refused with it: with a plan the strict check
		// already did.
		return nil, fieldRefusal("plan", "Choose one of your plans: a website you make takes its limits from one. No website was started.")
	case !slices.Contains(p.Makes.Plans, planRef):
		return nil, fieldRefusal("plan", "This plan is not one of yours, so no website was started. Choose one from the list.")
	case in.Copy == nil && !slices.Contains(installedPHP(), in.PHPVersion):
		// Installing one changes the server for everyone.
		return nil, fieldRefusal("php_version", "This PHP version is not on this server, so no website was started. Choose one from the list, or ask your host for another.")
	}
	saved, err := readPlans(o)
	if err != nil {
		log.Printf("plans: %s starts a website: %v", p.Login, err)
		return nil, huma.Error503ServiceUnavailable(resellerLater)
	}
	chosen := slices.IndexFunc(saved.Plans, func(plan plans.Plan) bool { return plan.ID == planRef })
	if chosen < 0 {
		return nil, fieldRefusal("plan", "Your host no longer has this plan, so no website was started. Reload the page and choose another.")
	}
	// WordPress and the listed apps have a database of their own on any plan;
	// this is the one a PHP website is made with on request.
	if in.Database && saved.Plans[chosen].Without(plans.ToolDatabases) {
		return nil, fieldRefusal("database", "This plan does not include databases, so no website was started. Make the website without one, or choose another plan.")
	}
	if in.Plan, err = planForCreate(o, planRef, &in.QuotaMiB); err != nil {
		return nil, err
	}
	who := madeFor(p)
	who.Customer = customer
	site := operator.NewWebsite{Login: p.Login, Since: p.Since, Customer: customer}
	if in.Copy != nil {
		site.CopyOf = in.Copy.AccountID
	}
	job, err := o.Wizard.StartFor(ctx, in, siteActor(ctx), wizard.Asked{
		For: who,
		Admit: func(take func(has, most int) error) error {
			return o.Operator.AdmitWebsite(site, planRef, take)
		},
		Free: func(accounts []hostaccounts.Account) error { return freeForReseller(o, p, in.Domain, accounts) },
	})
	if err != nil {
		return nil, resellerStartError(p, err)
	}
	return &websiteJobOutput{Body: websiteJobBody{Job: job.ForReseller()}}, nil
}

const resellerLater = "The server could not check this just now, so no website was started. Try again in a few minutes. If it keeps happening, ask your host."

// resellerStartError answers a refused start. What stops the server itself is
// logged for the host: the wizard's words for it are for who runs it.
func resellerStartError(p operator.Principal, err error) error {
	var refused *operator.WebsiteRefusal
	switch {
	case errors.As(err, &refused):
		if refused.Field != "" {
			return fieldRefusal(refused.Field, refused.Detail)
		}
		return huma.NewError(refused.Status, refused.Detail)
	case errors.Is(err, wizard.ErrInvalid), errors.Is(err, wizard.ErrConflict):
		return wizardError(err)
	}
	log.Printf("website for %s was not started: %v", p.Login, err)
	return huma.Error503ServiceUnavailable(resellerLater)
}

// freeForReseller refuses a domain that would give a reseller a foothold in
// a name that is not its own: one that is here already, one under or above a
// domain of a website that is not on its list, one under or above the
// server's own names, and a public suffix such as co.uk, which is above
// everybody's. A DNS zone and a domain's email here always carry the name of
// the hosting account they belong to, and the account stays while they do, so
// the accounts' domains cover both. The refusal does not say what is in the
// way, or whose.
func freeForReseller(o Options, p operator.Principal, domain string, accounts []hostaccounts.Account) error {
	refuse := func(detail string) error {
		return &wizard.Refusal{Reason: wizard.ErrConflict, Detail: detail, Field: "domain"}
	}
	key := bareDomain(domain)
	own, others, err := namesHere(o, p, accounts)
	if err != nil {
		return &wizard.Refusal{Reason: wizard.ErrUnavailable, Detail: err.Error()}
	}
	if slices.Contains(own, key) {
		return refuse("You have a website with the domain " + domain + " already, so no website was started. Choose another domain.")
	}
	suffix, _ := publicsuffix.PublicSuffix(key)
	if suffix == key || slices.ContainsFunc(others, func(name string) bool { return overlaps(key, name) }) {
		return refuse(domain + " cannot be used for a website of yours, so none was started: this server uses it already, or a name above or below it that is not yours. Choose another domain, or ask your host.")
	}
	return nil
}

// aliasFreeForCustomer reports whether a customer may add domain to a website
// it has. Below a name of its own it may: that gives it nothing it could not
// already do there. Elsewhere freeForReseller's rule holds, because a page at
// a name above or below another's website can set cookies for it and pass for
// it. The closest name decides, so a customer with client.example gets
// nothing below another's shop.client.example. A name another website has
// already is left to the account service, which refuses it for an admin too.
func aliasFreeForCustomer(o Options, p operator.Principal, domain string, accounts []hostaccounts.Account) (bool, error) {
	key := bareDomain(domain)
	own, others, err := namesHere(o, p, accounts)
	if err != nil {
		return false, err
	}
	// Of two names above the same one, the longer is the closer.
	closest := func(names []string) (length int) {
		for _, name := range names {
			if key == name || strings.HasSuffix(key, "."+name) {
				length = max(length, len(name))
			}
		}
		return length
	}
	if closest(own) > closest(others) {
		return true, nil
	}
	suffix, _ := publicsuffix.PublicSuffix(key)
	return suffix != key && !slices.ContainsFunc(others, func(name string) bool { return overlaps(key, name) }), nil
}

// namesHere lists the names in use on this server, without their www.: those
// of p's websites, and everybody else's with the server's own.
func namesHere(o Options, p operator.Principal, accounts []hostaccounts.Account) (own, others []string, err error) {
	add := func(to *[]string, names ...string) {
		for _, name := range names {
			if bare := bareDomain(name); bare != "" {
				*to = append(*to, bare)
			}
		}
	}
	add(&others, ownHosts(o)...)
	add(&others, o.DNSNameservers...)
	for _, a := range accounts {
		to := &others
		if p.Owns(a.ID) {
			to = &own
		}
		add(to, a.Domain)
		if a.SiteDomains != nil {
			add(to, a.SiteDomains.Aliases...)
		}
	}
	if o.Sites != nil {
		// The older static sites, which only an admin has.
		static, err := o.Sites.List()
		if err != nil {
			return nil, nil, err
		}
		for _, s := range static {
			add(&others, s.Domain)
		}
	}
	return own, others, nil
}

// bareDomain is the name without www., which is one name with it to the web
// server.
func bareDomain(name string) string {
	return strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), "."), "www.")
}

// overlaps reports whether the names are one name, or one lies under the
// other.
func overlaps(a, b string) bool {
	return a != "" && b != "" && (a == b || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a))
}

// resellerPlans is the plan list a reseller's form reads: its own, without
// what is on them.
func resellerPlans(ctx context.Context, o Options, p operator.Principal) (*planListOutput, error) {
	saved, err := readPlans(o)
	if err != nil {
		log.Printf("plans: %v", err)
		return nil, huma.Error503ServiceUnavailable("The server could not read your plans just now. Try again in a few minutes. If it keeps happening, ask your host.")
	}
	saved.Revision = 0
	saved.Plans = slices.DeleteFunc(slices.Clone(saved.Plans), func(plan plans.Plan) bool { return !slices.Contains(p.Makes.Plans, plan.ID) })
	out, _ := planAccounts(ctx, Options{}, saved)
	return &planListOutput{Body: out}, nil
}

func registerWebsiteAllowance(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-website-allowance", Method: http.MethodGet, Path: allowancePath, SkipValidateParams: true,
		Summary: "Read how many websites a reseller may make", Description: "For a reseller's own login that an admin lets make websites: how many it may have in all, how many it has, and how many more are being made for it. Any other login gets 403, and an admin 404: an admin makes as many as the server holds."},
		func(ctx context.Context, _ *struct{}) (*websiteAllowanceOutput, error) {
			p, ok := requestPrincipal(ctx)
			switch {
			case !ok || !p.Restricted():
				return nil, huma.Error404NotFound("Only a reseller has a number of websites. An admin makes as many as this server holds.")
			case o.Wizard == nil:
				return nil, huma.Error503ServiceUnavailable(wizardUnavailable)
			}
			return &websiteAllowanceOutput{Body: WebsiteAllowance{Most: p.Makes.Websites, Has: len(p.Websites), Making: o.Wizard.Making(madeFor(p))}}, nil
		})
}
