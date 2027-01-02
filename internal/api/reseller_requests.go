package api

import (
	"context"
	"net/http"
	"regexp"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/customerrequests"
	"sifruno/internal/operator"
)

// What a reseller's customers asked it for, and its answers: the admin's two
// routes (customer_requests.go) for the login of a reseller, about its own
// customers only. They have paths of their own, as my-customers has, so the
// admin's stay closed to every customer. The gate is the one of my-customers
// (internal/operator askingReseller): the reseller's own login, not a person
// it added nor a customer it has, and an admin viewing as the reseller reads
// and answers nothing.

const myRequestsPath = "/api/v1/my-customer-requests"

var myRequestAnswerPath = regexp.MustCompile(`^` + myRequestsPath + `/[a-f0-9]{32}/answer$`)

// myRequestAnswerFields are the answer's keys: the panel sends no email to a
// reseller's customers, so there is none to ask for.
var myRequestAnswerFields = []wizardField{{name: "state"}, {name: "note"}, {name: "expected_revision", whole: true}}

// MyRequestAnswerBody is a reseller's answer.
type MyRequestAnswerBody struct {
	State            string  `json:"state" doc:"done or declined."`
	Note             string  `json:"note" doc:"What the customer reads with it, at most 500 letters; empty for none."`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a request answered since is kept as it is (409)."`
}

type myRequestAnswerInput struct {
	RequestID string `path:"request_id"`
	Body      MyRequestAnswerBody
}

const (
	myRequestsAdmin   = "This list belongs to a reseller's own login. You find what your customers ask for on the page Requests."
	myRequestsNone    = "Your login has no customers of its own, so nobody asks it for anything here."
	myRequestsPerson  = "Only the login that added you reads and answers its customers' requests. Ask whoever sent you your setup link."
	myRequestsViewing = "You are viewing the panel as this reseller, and the answer is the reseller's own, so nothing changed."
)

// askedReseller is the reseller the session is for.
func askedReseller(ctx context.Context, o Options) (operator.Principal, customerrequests.Customer, error) {
	p, admitted := requestPrincipal(ctx)
	if !admitted || !p.Restricted() || p.TokenID != "" {
		return p, customerrequests.Customer{}, huma.Error403Forbidden(myRequestsAdmin)
	}
	if p.Login != p.Customer {
		return p, customerrequests.Customer{}, huma.Error403Forbidden(myRequestsPerson)
	}
	c, found := o.Operator.ResellerLogin(p.Customer)
	if !found {
		return p, customerrequests.Customer{}, huma.Error403Forbidden(myRequestsNone)
	}
	if o.ResellerRequests == nil {
		return p, customerrequests.Customer{}, huma.Error503ServiceUnavailable(requestsNotNow)
	}
	return p, customerrequests.Customer{Username: c.Username, Since: c.Since}, nil
}

func registerMyRequests(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "list-my-customer-requests", Method: http.MethodGet, Path: myRequestsPath, SkipValidateParams: true,
		Summary:     "What a reseller's customers asked it for",
		Description: "A reseller's own login, and an admin's viewing as one (any other login, a person it added included, and an admin's own session: 403; an API token: 403). Its own customers' requests only. Answered requests stay for 90 days, at most 100 of them; withdrawn ones are left out. No email goes to these customers, so mail_set is false and email is empty."},
		func(ctx context.Context, _ *struct{}) (*customerRequestsOutput, error) {
			_, host, err := askedReseller(ctx, o)
			if err != nil {
				return nil, err
			}
			all, err := o.ResellerRequests.For(host, time.Now())
			if err != nil {
				return nil, customerRequestError(ctx, o, err)
			}
			out := &customerRequestsOutput{Body: CustomerRequests{Items: []CustomerRequest{}}}
			for _, r := range all {
				if r.State == customerrequests.StateOpen {
					out.Body.Open++
				}
				out.Body.Items = append(out.Body.Items, customerRequestOf(o, r))
			}
			return out, nil
		})

	huma.Register(a, huma.Operation{OperationID: "answer-my-customer-request", Method: http.MethodPost, Path: myRequestsPath + "/{request_id}/answer", MaxBodyBytes: maxRequestBody, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "A reseller answers its customer's request",
		Description: "A reseller's own login only, with Origin and the CSRF header; an admin viewing as the reseller answers nothing (403). Marks an open request of one of its customers done or declined, with a note the customer reads or none. Another reseller's request is none (404). It changes nothing on the website. A request that was answered or withdrawn since stays as it is (409)."},
		func(ctx context.Context, in *myRequestAnswerInput) (*customerRequestOutput, error) {
			p, host, err := askedReseller(ctx, o)
			if err != nil {
				return nil, err
			}
			if p.Viewing() {
				return nil, huma.Error403Forbidden(myRequestsViewing)
			}
			if in.Body.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity(requestAnswerNotWhole)
			}
			answered, err := o.ResellerRequests.AnswerAs(host, in.RequestID, in.Body.State, in.Body.Note, p.Login, *in.Body.ExpectedRevision, time.Now())
			if answered.ID != "" {
				noteActivityID(ctx, websiteID, answered.Website)
				noteActivityID(ctx, "domain", answered.Domain)
			}
			if err != nil {
				return nil, customerRequestError(ctx, o, err)
			}
			noteActivityVariant(ctx, answered.State)
			return &customerRequestOutput{Body: customerRequestOf(o, answered)}, nil
		})
}
