package api

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/plans"
	"sifruno/internal/wizard"
)

// A test copy of a WordPress website (internal/wizard/copy.go). It is a new
// website: who may make one, on which domain and how many is decided where New
// website decides it (startWebsite). What is different is that everything but
// the domain comes from the website, and that the website must be one the login
// has.

// WebsiteCopyBody is a request for a test copy.
type WebsiteCopyBody struct {
	Domain           string `json:"domain" doc:"The copy's own domain, such as test.example.com: lowercase, and free on this server."`
	ExpectedRevision uint64 `json:"expected_revision" minimum:"1" doc:"The revision the website's entry had."`
}
type websiteCopyInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteCopyBody
}

// WebsiteCopyOf says which website one is a test copy of.
type WebsiteCopyOf struct {
	AccountID string `json:"account_id" doc:"The website's hosting account. Empty, as domain is, when the reader may not see that website."`
	Domain    string `json:"domain" doc:"Its domain; for a deleted one, the domain it had."`
	Deleted   bool   `json:"deleted" doc:"True when that website is no longer on this server."`
}

// WebsiteCopy is a test copy of a website.
type WebsiteCopy struct {
	AccountID string `json:"account_id"`
	Domain    string `json:"domain"`
}

const (
	websiteCopyKind    = "Only a WordPress website can have a test copy, so none was started."
	websiteCopyPlan    = "This website is not on one of the plans you make websites with, so no test copy was started. Ask your host for one."
	websiteCopyUnknown = "The panel could not read its plans, so it does not know which one the copy is to have and no test copy was started. Try again in a minute."
)

func registerWebsiteCopy(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "copy-website", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/copy", DefaultStatus: http.StatusAccepted, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary: "Make a test copy of a WordPress website", Description: "Starts the job that makes a second WordPress website with the same pages, pictures, plugins, themes, users and settings, on a domain of its own. The copy is a new website like any other: a hosting account of its own on the same plan, counted as one. The website is checked first and stays up and unchanged. The copy's addresses are changed, search engines are kept out, its timed jobs are off and its mail is held. For who may make websites: an admin, and a reseller for a website of its own. Read the job with GET /api/v1/websites/jobs/{id}."},
		func(ctx context.Context, in *websiteCopyInput) (*websiteJobOutput, error) {
			// The table (customer_routes.go) says the same of both: whose the
			// website is, and who makes websites.
			p, admitted := requestPrincipal(ctx)
			if !admitted || p.Restricted() && !p.Owns(in.AccountID) {
				return nil, huma.Error404NotFound(websiteNotFound)
			}
			site, account, err := findWebsite(ctx, o, in.AccountID)
			switch {
			case err != nil:
				return nil, err
			case site.State == partlyDeleted:
				return nil, huma.Error409Conflict(websitePartly)
			case site.Kind != wizard.KindWordPress:
				return nil, huma.Error409Conflict(websiteCopyKind)
			case in.Body.ExpectedRevision == 0:
				return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
			case in.Body.ExpectedRevision != account.Revision:
				return nil, huma.Error409Conflict(websiteStale)
			}
			plan, err := planOfSource(o, account)
			if err != nil {
				return nil, err
			}
			out, err := startWebsite(ctx, o, wizard.Input{Domain: in.Body.Domain, Copy: &wizard.Copy{AccountID: account.ID, ExpectedRevision: in.Body.ExpectedRevision}}, plan, "")
			if err != nil {
				return nil, err
			}
			noteActivityID(ctx, "copy_domain", out.Body.Job.Domain)
			return out, nil
		})
}

// planOfSource is the ID of the plan the website is on, or "".
func planOfSource(o Options, a hostaccounts.Account) (string, error) {
	if a.Plan == "" || a.Plan == "default" {
		return "", nil
	}
	saved, err := readPlans(o)
	if err != nil {
		log.Printf("plans: a test copy of %s: %v", a.Domain, err)
		return "", huma.Error503ServiceUnavailable(websiteCopyUnknown)
	}
	// An account can carry a name that is no plan here: it is on none then.
	p, _ := plans.Named(saved.Plans, a.Plan)
	return p.ID, nil
}

// addCopies says of each website which one it is a test copy of, and which
// copies it has. A reader who may not see every website learns the names of
// those it has.
func addCopies(ctx context.Context, jobs []wizard.Job, accounts []hostaccounts.Account, sites []Website) {
	p, admitted := requestPrincipal(ctx)
	may := func(id string) bool { return admitted && (!p.Restricted() || p.Owns(id)) }
	domains := make(map[string]string, len(accounts))
	for _, a := range accounts {
		domains[a.ID] = a.Domain
	}
	sources, copies, seen := map[string]*wizard.CopyOf{}, map[string][]WebsiteCopy{}, map[string]bool{}
	for _, j := range jobs {
		id := j.Result.AccountID
		domain, here := domains[id]
		if seen[id] {
			continue
		}
		seen[id] = true
		if j.CopyOf == nil || !here {
			continue
		}
		sources[id] = j.CopyOf
		if may(id) {
			copies[j.CopyOf.AccountID] = append(copies[j.CopyOf.AccountID], WebsiteCopy{AccountID: id, Domain: domain})
		}
	}
	for i := range sites {
		if sites[i].State == partlyDeleted {
			continue
		}
		sites[i].Copies = copies[sites[i].AccountID]
		source := sources[sites[i].AccountID]
		if source == nil {
			continue
		}
		of := &WebsiteCopyOf{}
		if domain, here := domains[source.AccountID]; here && may(source.AccountID) {
			of.AccountID, of.Domain = source.AccountID, domain
		} else if !here && admitted && !p.Restricted() {
			of.AccountID, of.Domain, of.Deleted = source.AccountID, source.Domain, true
		}
		sites[i].CopyOf = of
	}
}
