package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/customerrequests"
	"sifruno/internal/operator"
)

// What a customer asks its host for about one of its websites
// (internal/customerrequests), and what an admin answers. A customer's own
// login and the people it added send, read and withdraw that customer's
// requests on a website's page; a reseller does for the websites it has.
// Every admin reads all requests and answers them; an answer changes nothing
// on the website. A reseller's customer asks the reseller, in a store of its
// own (Options.ResellerRequests): the admin's page has none of them, the
// reseller's own login reads and answers those of its customers
// (reseller_requests.go), and the customer is told of neither. An admin viewing as a
// customer sees what that customer sees and sends nothing in its name. An API
// token reaches none of it (tokenRefusedRequests, and for the admin's page
// tokenArea in sites.go). The record of changes names the request and the
// website, never the customer's words or the note.

const (
	customerRequestsPath = "/api/v1/customer-requests"
	// lastAnswered is how many answered requests the website's page shows.
	lastAnswered = 5
	// maxRequestBody holds the longest text with every letter written as a
	// JSON escape.
	maxRequestBody = 16 << 10
)

// WebsiteRequest is a request as the customer that sent it reads it.
type WebsiteRequest struct {
	ID         string `json:"id"`
	Kind       string `json:"kind" enum:"disk,email,php,other" doc:"What is asked for: more disk space, more mailboxes or mailbox space, another PHP version, or something else."`
	Text       string `json:"text" doc:"The customer's own words: text, never markup, at most 1000 letters. Empty when it wrote none."`
	State      string `json:"state" enum:"open,done,declined"`
	SentAt     string `json:"sent_at" doc:"RFC 3339."`
	SentBy     string `json:"sent_by" doc:"The login that sent it: the customer's own, or a person's it added."`
	AnsweredAt string `json:"answered_at,omitempty" doc:"RFC 3339. Left out while it is open."`
	Note       string `json:"note,omitempty" doc:"What the host wrote with the answer: text, at most 500 letters. Left out when it wrote nothing."`
}

// WebsiteRequests are one customer's requests about one website.
type WebsiteRequests struct {
	CanAsk bool             `json:"can_ask" doc:"Whether this customer can send a request from the panel now. When it cannot, it reaches its host by the contact details."`
	Host   string           `json:"host" doc:"The name of who reads the requests and answers them. Empty when there is none to show: say your host."`
	Items  []WebsiteRequest `json:"items" doc:"Newest first: the open ones and the last answered ones, this customer's own only."`
}

// WebsiteRequestBody sends a request.
type WebsiteRequestBody struct {
	Kind string `json:"kind" doc:"disk, email, php or other."`
	Text string `json:"text" doc:"At most 1000 letters; needed for other only."`
}

// WebsiteRequestWithdrawBody takes an open request back.
type WebsiteRequestWithdrawBody struct {
	RequestID string `json:"request_id"`
}

// CustomerRequest is a request as an admin reads it.
type CustomerRequest struct {
	WebsiteRequest
	AccountID     string `json:"account_id" doc:"The website's hosting account."`
	Domain        string `json:"domain" doc:"The website's domain when the request was sent."`
	Customer      string `json:"customer" doc:"The customer's username."`
	CustomerName  string `json:"customer_name" doc:"The name on its login; empty when it has none."`
	CustomerThere bool   `json:"customer_there" doc:"False when that login was removed since."`
	CustomerReads bool   `json:"customer_reads" doc:"False when the customer can no longer open the website, so it does not read an answer: its login was removed, or the website was taken off it."`
	AnsweredBy    string `json:"answered_by,omitempty" doc:"The admin who answered. Left out while it is open, and when that was done with the server's access key, which names nobody."`
	Email         string `json:"email" doc:"Where an email to the customer about the answer goes: the address on its login. Empty when it has none, its sign-in is off, or it does not read an answer."`
	Told          string `json:"told,omitempty" enum:"waiting,sent,failed,unknown" doc:"How the email to the customer about the answer went. Left out when none was asked for."`
	ToldWhy       string `json:"told_why,omitempty" doc:"Why it did not go out, or has not yet."`
	Revision      uint64 `json:"revision" doc:"An answer names it as expected_revision."`
}

// CustomerRequests are every customer's.
type CustomerRequests struct {
	Open    int               `json:"open" doc:"How many wait for an answer."`
	MailSet bool              `json:"mail_set" doc:"Whether an account for outgoing email is saved, so that an answer can be emailed."`
	Items   []CustomerRequest `json:"items" doc:"Newest first."`
}

// CustomerRequestAnswerBody answers a request.
type CustomerRequestAnswerBody struct {
	State            string  `json:"state" doc:"done or declined."`
	Note             string  `json:"note" doc:"What the customer reads with it, at most 500 letters; empty for none."`
	Email            bool    `json:"email,omitempty" doc:"Also email the customer that there is an answer. The email has neither the note nor what the customer wrote."`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a request answered since is kept as it is (409)."`
}

type websiteRequestsInput struct {
	AccountID string `path:"account_id"`
}
type websiteRequestSendInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteRequestBody
}
type websiteRequestWithdrawInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteRequestWithdrawBody
}
type customerRequestAnswerInput struct {
	RequestID string `path:"request_id"`
	Body      CustomerRequestAnswerBody
}
type websiteRequestsOutput struct{ Body WebsiteRequests }
type customerRequestsOutput struct{ Body CustomerRequests }
type customerRequestOutput struct{ Body CustomerRequest }

var customerRequestAnswerPath = regexp.MustCompile(`^` + customerRequestsPath + `/[a-f0-9]{32}/answer$`)

func isCustomerRequestsPath(p string) bool {
	return p == customerRequestsPath || strings.HasPrefix(p, customerRequestsPath+"/") || p == myRequestsPath || strings.HasPrefix(p, myRequestsPath+"/")
}

func allowedCustomerRequestsMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && (customerRequestAnswerPath.MatchString(r.URL.Path) || myRequestAnswerPath.MatchString(r.URL.Path))
}

// customerRequestAnswerFields are the answer's keys for
// prepareStrictJSONWithin.
var customerRequestAnswerFields = []wizardField{{name: "state"}, {name: "note"}, {name: "email", flag: true, optional: true}, {name: "expected_revision", whole: true}}

// tokenRefusedRequests is true on a website's requests, whatever the method.
func tokenRefusedRequests(p string) bool {
	rest, ok := strings.CutPrefix(p, "/api/v1/websites/sites/")
	parts := strings.Split(rest, "/")
	return ok && len(parts) >= 2 && (parts[1] == "requests" || parts[1] == "request-send" || parts[1] == "request-withdraw")
}

const (
	requestsNoStore       = "This panel cannot keep requests, so nothing changed. Restart Sifruno so it opens its state folder (customer-requests) again; if that does not help, check the Sifruno service log (journalctl -u sifruno)."
	requestsUnreadable    = "The requests of customers could not be read: the file that keeps them is damaged. Nothing was changed, and no website is affected. Move the file named under Technical details out of the way; the requests in it are then gone from the panel."
	requestsUnwritable    = "The answer could not be saved: the panel could not write the file that keeps the requests. Nothing changed. Check that this server has free disk space, then try again."
	requestsNotNow        = "Your requests could not be read or saved just now, so nothing changed. Try again later, or reach your host with its contact details."
	requestsAdminReads    = "These are one customer's requests, as that customer sees them. Read and answer every customer's on the page Requests."
	requestsViewing       = "You are viewing the panel as this customer, and a request is the customer's own, so nothing changed. Go back to the admin view to change the website, or to answer on the page Requests."
	requestsOtherHost     = "Your login cannot send a request from here, so nothing was sent. Reach your host with its contact details."
	requestTooManyOpen    = "You have 3 open requests for this website, which is the most at a time, so this one was not sent. Wait for an answer, or withdraw one you no longer need, then send it again."
	requestTooManyToday   = "10 requests were sent from your login and your people's in the last 24 hours, which is the most in a day, so this one was not sent. Send it tomorrow, or reach your host with its contact details."
	requestNoRoom         = "Your host has too many open requests to take another one, so yours was not sent. Reach your host with its contact details."
	requestGone           = "This request is no longer here, so nothing changed. Load the page again to see the ones there are."
	requestAnswered       = "Your host answered this request meanwhile, so it was not withdrawn. Load the page again to read the answer."
	requestStale          = "This request was answered after the page loaded it, so this answer was not saved. The first one stands."
	requestWithdrawn      = "The customer withdrew this request after the page loaded it, so there is nothing to answer. Nothing was saved."
	requestAnswerNotWhole = "The answer did not say which state of the request it is for, so nothing changed. Reload the page, then answer again."
)

// customerRequestError is the answer to a request that could not be read or
// changed. Only an admin is told of the file.
func customerRequestError(ctx context.Context, o Options, err error) error {
	var field *customerrequests.FieldError
	switch {
	case errors.As(err, &field):
		return huma.Error422UnprocessableEntity(field.Why+" Nothing changed.", &huma.ErrorDetail{Location: "body." + field.Field, Message: "customerrequests: " + field.Field})
	case errors.Is(err, customerrequests.ErrNotFound):
		return huma.Error404NotFound(requestGone)
	case errors.Is(err, customerrequests.ErrStale):
		return huma.Error409Conflict(requestStale)
	case errors.Is(err, customerrequests.ErrWithdrawn):
		return huma.Error409Conflict(requestWithdrawn)
	case errors.Is(err, customerrequests.ErrAnswered):
		return huma.Error409Conflict(requestAnswered)
	case errors.Is(err, customerrequests.ErrOpen):
		return huma.Error409Conflict(requestTooManyOpen)
	case errors.Is(err, customerrequests.ErrDay):
		return huma.Error409Conflict(requestTooManyToday)
	case errors.Is(err, customerrequests.ErrFull):
		return huma.Error409Conflict(requestNoRoom)
	case !mayNameOthers(ctx):
		log.Printf("customer requests: %v", err)
		return huma.Error503ServiceUnavailable(requestsNotNow)
	case errors.Is(err, customerrequests.ErrUnreadable):
		return huma.Error503ServiceUnavailable(requestsUnreadable, err)
	}
	return huma.Error503ServiceUnavailable(requestsUnwritable, err)
}

// requestsOf is the customer the session is for, and whose customer it is.
// The customer table already holds the website to that customer (ownWebsite);
// this is for a session that has none, an admin's own.
func requestsOf(ctx context.Context, o Options) (operator.Principal, operator.CustomerHost, error) {
	p, admitted := requestPrincipal(ctx)
	if !admitted || !p.Restricted() || p.TokenID != "" {
		return p, operator.CustomerHost{}, huma.Error403Forbidden(requestsAdminReads)
	}
	c, found := o.Operator.CustomerHost(p.Customer)
	if !found {
		return p, c, huma.Error403Forbidden(requestsOtherHost)
	}
	if requestsStore(o, c) == nil {
		log.Print("customer requests: the state folder customer-requests or reseller-requests is not open")
		return p, c, huma.Error503ServiceUnavailable(requestsNotNow)
	}
	return p, c, nil
}

// requestsStore is where the customer's requests are: its reseller's, or the
// admins'.
func requestsStore(o Options, c operator.CustomerHost) *customerrequests.Store {
	if c.Reseller {
		return o.ResellerRequests
	}
	return o.Requests
}

// canAsk: a customer whose reseller is not there, or is turned off, has nobody
// who reads what it sends.
func canAsk(c operator.CustomerHost) bool { return !c.Reseller || c.Under != "" && !c.Off }

// requestsHost is the name of who reads the customer's requests. The contact
// details of a reseller's customer are the server's own while its reseller has
// no brand (contactBrand), and that is not who reads them.
func requestsHost(o Options, login string, c operator.CustomerHost) string {
	b, alone, err := contactBrand(o, login)
	if err != nil || c.Reseller && !alone {
		return ""
	}
	if alone || o.HostContact == nil {
		return b.Contact().Name
	}
	saved, err := o.HostContact.Read()
	if err != nil {
		return ""
	}
	return b.Over(saved.Contact).Name
}

// requestsToChange is requestsOf for a change: an admin viewing as the
// customer makes none.
func requestsToChange(ctx context.Context, o Options) (operator.Principal, operator.CustomerHost, error) {
	p, c, err := requestsOf(ctx, o)
	switch {
	case err != nil:
	case p.Viewing():
		err = huma.Error403Forbidden(requestsViewing)
	case !canAsk(c):
		err = huma.Error403Forbidden(requestsOtherHost)
	}
	return p, c, err
}

func requester(c operator.CustomerHost) customerrequests.Customer {
	return customerrequests.Customer{Username: c.Username, Since: c.Since}
}

// websiteRequests answers the customer's requests about the website.
func websiteRequests(ctx context.Context, o Options, accountID string, p operator.Principal, c operator.CustomerHost) (*websiteRequestsOutput, error) {
	all, err := requestsStore(o, c).Of(accountID, requester(c), time.Now())
	if err != nil {
		return nil, customerRequestError(ctx, o, err)
	}
	// The last answered ones by their answer: one that waited long is not
	// older than the ones sent after it.
	answered := slices.DeleteFunc(slices.Clone(all), func(r customerrequests.Request) bool { return r.State == customerrequests.StateOpen })
	slices.SortStableFunc(answered, func(a, b customerrequests.Request) int { return b.ClosedAt.Compare(a.ClosedAt) })
	shown := map[string]bool{}
	for _, r := range answered[:min(len(answered), lastAnswered)] {
		shown[r.ID] = true
	}
	out := &websiteRequestsOutput{Body: WebsiteRequests{CanAsk: canAsk(c), Host: requestsHost(o, p.Login, c), Items: []WebsiteRequest{}}}
	for _, r := range all {
		if r.State == customerrequests.StateOpen || shown[r.ID] {
			out.Body.Items = append(out.Body.Items, websiteRequestOf(r))
		}
	}
	return out, nil
}

func websiteRequestOf(r customerrequests.Request) WebsiteRequest {
	out := WebsiteRequest{ID: r.ID, Kind: r.Kind, Text: r.Text, State: r.State, SentAt: r.SentAt.UTC().Format(time.RFC3339), SentBy: r.By, Note: r.Note}
	if !r.ClosedAt.IsZero() {
		out.AnsweredAt = r.ClosedAt.UTC().Format(time.RFC3339)
	}
	return out
}

// RequestReader is where an email about the answer goes: the customer that
// asked, while it has the website, its sign-in is on and it has an address.
func RequestReader(m *operator.Manager, website string, who customerrequests.Customer) (customerrequests.Reader, bool) {
	if c, found := m.CustomerHost(who.Username); !found || !c.Since.Equal(who.Since) {
		return customerrequests.Reader{}, false
	}
	for _, owner := range m.WebsiteOwners(website) {
		if owner.Username == who.Username {
			return customerrequests.Reader{Name: owner.Name, Address: owner.Email, SignsIn: owner.SignsIn}, true
		}
	}
	return customerrequests.Reader{}, false
}

// customerRequestOf is the request for who answers it.
func customerRequestOf(o Options, r customerrequests.Request) CustomerRequest {
	c, found := o.Operator.CustomerHost(r.Customer.Username)
	there := found && c.Since.Equal(r.Customer.Since)
	if !there {
		c.Name = ""
	}
	to, _ := RequestReader(o.Operator, r.Website, r.Customer)
	return CustomerRequest{WebsiteRequest: websiteRequestOf(r), AccountID: r.Website, Domain: r.Domain, Customer: r.Customer.Username,
		CustomerName: c.Name, CustomerThere: there, CustomerReads: there && o.Operator.CustomerHasWebsite(r.Customer.Username, r.Website), AnsweredBy: r.AnsweredBy, Email: to.Address, Told: r.Told, ToldWhy: r.ToldWhy, Revision: r.Revision}
}

func registerCustomerRequests(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-website-requests", Method: http.MethodGet, Path: "/api/v1/websites/sites/{account_id}/requests", SkipValidateParams: true,
		Summary:     "What the customer asked its host about a website",
		Description: "A customer's session, and an admin's viewing as one: that customer's own requests about one of its websites, never another customer's (an admin's own session: 403; an API token: 403). A reseller's customer asks its reseller here the same way, and is not told that it is one."},
		func(ctx context.Context, in *websiteRequestsInput) (*websiteRequestsOutput, error) {
			p, c, err := requestsOf(ctx, o)
			if err != nil {
				return nil, err
			}
			return websiteRequests(ctx, o, in.AccountID, p, c)
		})

	huma.Register(a, huma.Operation{OperationID: "send-website-request", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/request-send", MaxBodyBytes: maxRequestBody, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Ask the host for something about a website",
		Description: "A customer's own session, with Origin and the CSRF header (an admin's, and one viewing as a customer: 403; an API token: 403). At most 3 open ones for a website and 10 in 24 hours (409). The same request again while the first is open changes nothing. Answers the customer's requests about the website."},
		func(ctx context.Context, in *websiteRequestSendInput) (*websiteRequestsOutput, error) {
			p, c, err := requestsToChange(ctx, o)
			if err != nil {
				return nil, err
			}
			site, _, err := findWebsite(ctx, o, in.AccountID)
			if err != nil {
				return nil, err
			}
			var host customerrequests.Customer
			if c.Reseller {
				host = customerrequests.Customer{Username: c.Under, Since: c.UnderSince}
			}
			sent, err := requestsStore(o, c).Send(customerrequests.Request{Website: site.AccountID, Domain: site.Domain, Customer: requester(c), Host: host, By: p.Login, Kind: in.Body.Kind, Text: in.Body.Text}, time.Now())
			if err != nil {
				return nil, customerRequestError(ctx, o, err)
			}
			noteActivityID(ctx, "request_id", sent.ID)
			return websiteRequests(ctx, o, site.AccountID, p, c)
		})

	huma.Register(a, huma.Operation{OperationID: "withdraw-website-request", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/request-withdraw", BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Withdraw a request the host has not answered",
		Description: "As sending one. Its text is removed at once; a request the host answered stays (409). Answers the customer's requests about the website."},
		func(ctx context.Context, in *websiteRequestWithdrawInput) (*websiteRequestsOutput, error) {
			p, c, err := requestsToChange(ctx, o)
			if err != nil {
				return nil, err
			}
			site, _, err := findWebsite(ctx, o, in.AccountID)
			if err != nil {
				return nil, err
			}
			if err := requestsStore(o, c).Withdraw(in.Body.RequestID, site.AccountID, requester(c), time.Now()); err != nil {
				return nil, customerRequestError(ctx, o, err)
			}
			noteActivityID(ctx, "request_id", in.Body.RequestID)
			return websiteRequests(ctx, o, site.AccountID, p, c)
		})

	huma.Register(a, huma.Operation{OperationID: "list-customer-requests", Method: http.MethodGet, Path: customerRequestsPath, SkipValidateParams: true,
		Summary:     "What every customer asked for",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403). What a reseller's customers asked the reseller is not among them. Answered requests stay for 90 days, at most 500 of them; withdrawn ones are left out."},
		func(ctx context.Context, _ *struct{}) (*customerRequestsOutput, error) {
			if err := customerRequestsAdmin(ctx, o); err != nil {
				return nil, err
			}
			all, err := o.Requests.All(time.Now())
			if err != nil {
				return nil, customerRequestError(ctx, o, err)
			}
			out := &customerRequestsOutput{Body: CustomerRequests{Items: []CustomerRequest{}}}
			if o.Outmail != nil {
				_, out.Body.MailSet, _ = o.Outmail.Account()
			}
			for _, r := range all {
				if r.State == customerrequests.StateOpen {
					out.Body.Open++
				}
				out.Body.Items = append(out.Body.Items, customerRequestOf(o, r))
			}
			return out, nil
		})

	huma.Register(a, huma.Operation{OperationID: "answer-customer-request", Method: http.MethodPost, Path: customerRequestsPath + "/{request_id}/answer", MaxBodyBytes: maxRequestBody, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Answer a customer's request",
		Description: "An admin's own session only, with Origin and the CSRF header. Marks an open request done or declined, with a note the customer reads or none. With email true the panel also emails the customer that there is an answer, a moment later; told says how that went. It changes nothing on the website. A request that was answered or withdrawn since stays as it is (409)."},
		func(ctx context.Context, in *customerRequestAnswerInput) (*customerRequestOutput, error) {
			if err := customerRequestsAdmin(ctx, o); err != nil {
				return nil, err
			}
			if in.Body.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity(requestAnswerNotWhole)
			}
			p, _ := requestPrincipal(ctx)
			answered, err := o.Requests.Answer(in.RequestID, in.Body.State, in.Body.Note, p.Admin, in.Body.Email, *in.Body.ExpectedRevision, time.Now())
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

// customerRequestsAdmin is the second lock of the admin's two routes, behind
// the customer table (adminOnly) and the token areas.
func customerRequestsAdmin(ctx context.Context, o Options) error {
	if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() || p.TokenID != "" {
		return huma.Error403Forbidden("Only an admin of this server reads and answers its customers' requests, so nothing changed. Sign in as an admin, then try again.")
	}
	if o.Requests == nil {
		return huma.Error503ServiceUnavailable(requestsNoStore)
	}
	return nil
}

// forgetRequests drops a deleted website's requests. The delete already
// happened, so a failure is logged only.
func forgetRequests(o Options, accountID string) {
	for _, store := range []*customerrequests.Store{o.Requests, o.ResellerRequests} {
		if store == nil {
			continue
		}
		if err := store.Forget(accountID); err != nil {
			log.Printf("customer requests: website %s was deleted but its requests could not be removed: %v", accountID, err)
		}
	}
}
