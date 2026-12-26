package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/operator"
)

// A person a customer added reaches that customer's websites through the
// panel's own checks and no other's, changes there are its own in Activity and
// in the website's history, and adding one is recorded without the link.
func TestAPersonThroughThePanel(t *testing.T) {
	a := newActivityFixture(t)
	admin, csrf := websiteSignIn(t, a.siteFixture)
	customer, customerCSRF := customerSession(t, a.siteFixture, admin, csrf, "bakery", loopback(a.siteFixture), a.site.AccountID)
	const add = "/api/v1/session/people/bakery.ali/add"

	// The customer's own route takes its password and code; without them
	// nothing happens, and the refused try is recorded.
	if w := websiteRequest(a.handler, "POST", add, map[string]string{"name": "Ali"}, customer, customerCSRF); w.Code != 400 || problem(w) != "invalid_request" {
		t.Fatalf("no proof: %d %s", w.Code, w.Body.String())
	}
	wantEntry(t, a.newest(t), "customer:bakery", false, "operator-add-person", map[string]string{"username": "bakery.ali"}, 400)
	w := websiteRequest(a.handler, "GET", "/api/v1/session/people", nil, customer, "")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"items":[],"capacity":10}` {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}

	// An admin adds the person, who sets up its own login.
	w = websiteRequest(a.handler, "POST", "/api/v1/session/customers/bakery/people", map[string]string{"username": "bakery.ali", "name": "Ali"}, admin, csrf)
	var made operator.PersonSetupLink
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &made) != nil {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	wantEntry(t, a.newest(t), "local-operator", false, "operator-customer-add-person", map[string]string{"username": "bakery"}, 200)
	_, token, _ := strings.Cut(made.SetupLink, "/setup#")
	w = websiteRequest(a.handler, "POST", "/api/v1/session/customer-setup/begin", map[string]string{"token": token}, nil, "")
	var issued struct {
		Secret string `json:"secret"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &issued) != nil {
		t.Fatalf("begin: %d", w.Code)
	}
	w = websiteRequest(a.handler, "POST", "/api/v1/session/customer-setup/finish", map[string]string{"token": token, "password": "a long enough password", "totp_code": testCode(issued.Secret, time.Now().Unix()/30)}, nil, "")
	var session operator.Session
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &session) != nil || !session.Person {
		t.Fatalf("finish: %d %s", w.Code, w.Body.String())
	}
	ali, aliCSRF := w.Result().Cookies()[0], session.CSRFToken

	// It sees the customer's website, and gets what the customer gets where
	// the customer may do nothing.
	list := websiteRequest(a.handler, "GET", "/api/v1/websites/sites", nil, ali, "")
	if list.Code != 200 || !strings.Contains(list.Body.String(), a.site.AccountID) {
		t.Fatalf("websites: %d %s", list.Code, list.Body.String())
	}
	one := "/api/v1/websites/sites/" + a.site.AccountID
	if w := websiteRequest(a.handler, "GET", one, nil, ali, ""); w.Code != 200 {
		t.Fatalf("its website: %d", w.Code)
	}
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/v1/websites/sites/" + strings.Repeat("f", 32)}, {"POST", one + "/state"}, {"GET", "/api/v1/session/customers"}, {"GET", "/api/v1/session/people"},
		{"POST", "/api/v1/session/people/bakery.eve/add"}, {"POST", "/api/v1/session/customers/bakery/people"}, {"GET", "/api/v1/activity"},
	} {
		theirs, customers := websiteRequest(a.handler, r.method, r.path, map[string]string{}, ali, aliCSRF), websiteRequest(a.handler, r.method, r.path, map[string]string{}, customer, customerCSRF)
		own := strings.HasPrefix(r.path, "/api/v1/session/people")
		if theirs.Code < 400 || !own && theirs.Code != customers.Code || own && theirs.Code != 403 {
			t.Fatalf("%s %s: %d for the person, %d for the customer", r.method, r.path, theirs.Code, customers.Code)
		}
	}

	// No API token uses these routes, and no answer or record holds the link.
	apiToken := createToken(t, a.handler, admin, csrf, "Billing")
	routes := []struct{ method, path, operation string }{
		{"GET", "/api/v1/session/people", "operator-people"},
		{"POST", add, "operator-add-person"},
		{"POST", "/api/v1/session/people/bakery.ali/setup-link", "operator-person-setup-link"},
		{"POST", "/api/v1/session/people/bakery.ali/remove", "operator-remove-person"},
		{"POST", "/api/v1/session/customers/bakery/people", "operator-customer-add-person"},
	}
	for _, r := range routes {
		if w := clientRequest(a.handler, false, r.method, r.path, apiToken.Token, map[string]string{}); w.Code != 403 || problem(w) != "token_not_allowed" {
			t.Fatalf("%s %s with a token: %d %s", r.method, r.path, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(a.handler, "POST", "/api/v1/session/people/bakery.ali/state", map[string]string{}, customer, customerCSRF); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("an action there is not: %d", w.Code)
	}
	for _, e := range a.recorded(t) {
		if b, _ := json.Marshal(e); strings.Contains(string(b), token) {
			t.Fatal("Activity holds a link")
		}
	}

	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string                `json:"operationId"`
			Security    []map[string][]string `json:"security"`
		}
	}
	if json.Unmarshal(websiteRequest(a.handler, "GET", "/openapi.json", nil, admin, "").Body.Bytes(), &spec) != nil {
		t.Fatal("invalid OpenAPI")
	}
	for _, r := range routes {
		op := spec.Paths[strings.NewReplacer("/bakery.ali", "/{username}", "/bakery/", "/{username}/").Replace(r.path)][strings.ToLower(r.method)]
		if op.OperationID != r.operation || len(op.Security) != 1 || slices.Contains(mapKeys(op.Security[0]), "apiToken") {
			t.Fatalf("%s in OpenAPI: %+v", r.path, op)
		}
	}
}

// Who made a change to a zone or a mailbox: a person reads its own as "you",
// and the customer's as another login of the same website.
func TestAPersonReadsItsOwnChangesAsItsOwn(t *testing.T) {
	for _, c := range []struct{ reader, actor, want string }{
		{"bakery.ali", "customer:bakery.ali", "you"}, {"bakery.ali", "customer:bakery", "customer"}, {"bakery", "customer:bakery.ali", "customer"}, {"bakery.ali", "local-operator", "host"},
	} {
		if got := dnsActorFor("customer:"+c.reader, c.actor); got != c.want {
			t.Fatalf("%s reads a change of %s as %q, want %q", c.reader, c.actor, got, c.want)
		}
	}
}
