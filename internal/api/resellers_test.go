package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/operator"
)

// setUpFromLink opens a setup link as its customer does and answers the
// session it starts.
func setUpFromLink(t *testing.T, h http.Handler, link string) (*http.Cookie, string) {
	t.Helper()
	_, token, _ := strings.Cut(link, "/setup#")
	w := websiteRequest(h, "POST", "/api/v1/session/customer-setup/begin", map[string]string{"token": token}, nil, "")
	var issued struct {
		Secret string `json:"secret"`
	}
	if token == "" || w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &issued) != nil {
		t.Fatalf("begin setup: %d", w.Code)
	}
	body := map[string]string{"token": token, "totp_code": testCode(issued.Secret, time.Now().Unix()/30)}
	body["pass"+"word"] = customerTestPassword
	w = websiteRequest(h, "POST", "/api/v1/session/customer-setup/finish", body, nil, "")
	var session operator.Session
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &session) != nil || len(w.Result().Cookies()) != 1 {
		t.Fatalf("finish setup: %d", w.Code)
	}
	return w.Result().Cookies()[0], session.CSRFToken
}

// A reseller's customer is held to its websites by the panel's own checks, as
// any customer is; what the reseller does is its own in Activity, without the
// link; and nobody reaches the reseller's routes who should not.
func TestAResellerThroughThePanel(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	makeSite(t, runner, "other.example", "8.3")
	store := openActivity(t, realTempDir(t)+"/activity")
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, Sites: f.store, Trail: f.journal, Activity: store, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	a := activityFixture{siteFixture: f, site: site, store: store}
	first, second := site.AccountID, broker.accounts[1].ID
	admin, csrf := websiteSignIn(t, f)
	agency, agencyCSRF := customerSession(t, f, admin, csrf, "agency", loopback(f), first, second)
	cafe, cafeCSRF := customerSession(t, f, admin, csrf, "cafe", loopback(f), second)
	const own = "/api/v1/session/my-customers"

	// The grant is an admin's alone.
	const grant = "/api/v1/session/customers/agency/reseller"
	if w := websiteRequest(f.handler, "POST", grant, map[string]int{"customers": 5}, agency, agencyCSRF); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("a customer makes itself a reseller: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", own, map[string]any{"username": "bakery", "websites": []string{first}}, agency, agencyCSRF); w.Code != 403 || problem(w) != "reseller_only" {
		t.Fatalf("a customer that is no reseller adds one: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", grant, map[string]int{"customers": 5}, admin, csrf); w.Code != 200 {
		t.Fatalf("the grant: %d %s", w.Code, w.Body.String())
	}
	wantEntry(t, a.newest(t), "local-operator", false, "operator-customer-reseller", map[string]string{"username": "agency"}, 200)

	w := websiteRequest(f.handler, "POST", own, map[string]any{"username": "bakery", "websites": []string{first}}, agency, agencyCSRF)
	var made operator.CustomerSetupLink
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &made) != nil || made.Under != "agency" {
		t.Fatalf("the reseller adds a customer: %d %s", w.Code, w.Body.String())
	}
	if e := a.newest(t); e.Actor != "customer:agency" || e.Operation != "operator-my-customer-create" || e.Status != 200 {
		t.Fatalf("recorded as %+v", e)
	}
	bakery, bakeryCSRF := setUpFromLink(t, f.handler, made.SetupLink)

	// It has one of the reseller's websites, and not the other: the panel
	// answers for that one what it answers for one that does not exist.
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, bakery, ""); w.Code != 200 || !strings.Contains(w.Body.String(), first) || strings.Contains(w.Body.String(), second) || strings.Contains(w.Body.String(), "other.example") {
		t.Fatalf("its websites: %d %s", w.Code, w.Body.String())
	}
	get := func(id string) string {
		w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+id, nil, bakery, "")
		return strings.ReplaceAll(http.StatusText(w.Code)+w.Body.String(), id, "ID")
	}
	if !strings.HasPrefix(get(first), "OK") || !strings.HasPrefix(get(second), "Not Found") || get(second) != get(strings.Repeat("f", 32)) {
		t.Fatalf("its website %q, the reseller's other %q", get(first), get(second))
	}
	// The reseller's customer is no reseller, and an ordinary customer
	// reaches neither of them.
	routes := []struct{ method, path, operation string }{
		{"GET", own, "operator-my-customers"},
		{"POST", own, "operator-my-customer-create"},
		{"POST", own + "/bakery/websites", "operator-my-customer-websites"},
		{"POST", own + "/bakery/profile", "operator-my-customer-profile"},
		{"POST", own + "/bakery/state", "operator-my-customer-state"},
		{"POST", own + "/bakery/setup-link", "operator-my-customer-setup-link"},
		{"POST", own + "/bakery/delete", "operator-my-customer-delete"},
	}
	apiToken := createToken(t, f.handler, admin, csrf, "Billing")
	for _, r := range routes {
		for who, as := range map[string]struct {
			cookie *http.Cookie
			csrf   string
		}{"the reseller's customer": {bakery, bakeryCSRF}, "another customer": {cafe, cafeCSRF}} {
			if w := websiteRequest(f.handler, r.method, r.path, map[string]any{}, as.cookie, as.csrf); w.Code != 403 || problem(w) != "reseller_only" {
				t.Fatalf("%s asks %s %s: %d %s", who, r.method, r.path, w.Code, w.Body.String())
			}
		}
		if w := websiteRequest(f.handler, r.method, r.path, map[string]any{}, admin, csrf); w.Code != 403 || problem(w) != "customer_only" {
			t.Fatalf("an admin asks %s %s: %d %s", r.method, r.path, w.Code, w.Body.String())
		}
		if w := clientRequest(f.handler, false, r.method, r.path, apiToken.Token, map[string]string{}); w.Code != 403 || problem(w) != "token_not_allowed" {
			t.Fatalf("%s %s with a token: %d %s", r.method, r.path, w.Code, w.Body.String())
		}
		if r.method == "POST" {
			if w := websiteRequest(f.handler, r.method, r.path, map[string]any{}, agency, ""); w.Code != 403 {
				t.Fatalf("%s without a CSRF token: %d", r.path, w.Code)
			}
		}
	}
	// The admin's own routes stay closed to a reseller, for its own customer
	// too, and an action there is not is none.
	for _, path := range []string{"/websites", "/profile", "/state", "/setup-link", "/delete", "/people", "/reseller"} {
		if w := websiteRequest(f.handler, "POST", "/api/v1/session/customers/bakery"+path, map[string]any{}, agency, agencyCSRF); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Fatalf("the reseller asks the admin's %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	for _, path := range []string{"/reseller", "/people", "/view-as"} {
		if w := websiteRequest(f.handler, "POST", own+"/bakery"+path, map[string]any{}, agency, agencyCSRF); w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}

	// A customer that is not its own: refused, recorded, and unchanged.
	if w := websiteRequest(f.handler, "POST", own+"/cafe/state", map[string]bool{"disabled": true}, agency, agencyCSRF); w.Code != 404 || problem(w) != "customer_not_found" {
		t.Fatalf("another's customer: %d %s", w.Code, w.Body.String())
	}
	wantEntry(t, a.newest(t), "customer:agency", false, "operator-my-customer-state", map[string]string{"username": "cafe"}, 404)
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cafe, ""); w.Code != 200 {
		t.Fatalf("the other customer afterwards: %d", w.Code)
	}
	// An admin is told why it cannot take the website away.
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/customers/agency/websites", map[string]any{"websites": []string{second}}, admin, csrf); w.Code != 409 || problem(w) != "website_with_customer" || !strings.Contains(w.Body.String(), "bakery") {
		t.Fatalf("the website in use: %d %s", w.Code, w.Body.String())
	}
	_, link, _ := strings.Cut(made.SetupLink, "/setup#")
	for _, e := range a.recorded(t) {
		if b, _ := json.Marshal(e); strings.Contains(string(b), link) {
			t.Fatal("Activity holds a link")
		}
	}

	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string                `json:"operationId"`
			Security    []map[string][]string `json:"security"`
		}
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
				Required   []string                   `json:"required"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if json.Unmarshal(websiteRequest(f.handler, "GET", "/openapi.json", nil, admin, "").Body.Bytes(), &spec) != nil {
		t.Fatal("invalid OpenAPI")
	}
	routes = append(routes, struct{ method, path, operation string }{"POST", grant, "operator-customer-reseller"})
	for _, r := range routes {
		op := spec.Paths[strings.NewReplacer("/bakery", "/{username}", "/agency", "/{username}").Replace(r.path)][strings.ToLower(r.method)]
		if op.OperationID != r.operation || len(op.Security) != 1 || slices.Contains(mapKeys(op.Security[0]), "apiToken") {
			t.Fatalf("%s in OpenAPI: %+v", r.path, op)
		}
	}
	// The answers hold what the document says they hold, and no more.
	for name, answer := range map[string]any{"OperatorCustomerLogin": operator.CustomerLogin{}, "OperatorCustomerSetupLink": operator.CustomerSetupLink{}} {
		var fields map[string]json.RawMessage
		b, _ := json.Marshal(answer)
		_ = json.Unmarshal(b, &fields)
		have, said, required := slices.Sorted(maps.Keys(fields)), slices.Sorted(maps.Keys(spec.Components.Schemas[name].Properties)), slices.Sorted(slices.Values(spec.Components.Schemas[name].Required))
		if len(have) == 0 || !slices.Equal(have, said) || !slices.Equal(have, required) {
			t.Fatalf("%s answers %v, the document says %v and requires %v", name, have, said, required)
		}
	}
}

// WHMCS cannot give a website to a login its reseller decides over.
func TestABillingTokenIsRefusedForAResellersCustomer(t *testing.T) {
	f, _, _, site, other := domainsFixture(t)
	admin, csrf := websiteSignIn(t, f)
	agency, agencyCSRF := customerSession(t, f, admin, csrf, "agency", loopback(f), site.AccountID)
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/customers/agency/reseller", map[string]int{"customers": 1}, admin, csrf); w.Code != 200 {
		t.Fatalf("the grant: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/session/my-customers", map[string]any{"username": "bakery", "websites": []string{site.AccountID}}, agency, agencyCSRF); w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	token := scopedToken(t, f.handler, admin, csrf, "WHMCS", "websites_sign_in")
	for _, website := range []Website{site, other} {
		w := clientRequest(f.handler, false, "POST", customerLoginPath(website), token.Token, map[string]any{"username": "bakery"})
		if w.Code != 409 || !strings.Contains(w.Body.String(), "belongs to a reseller") || strings.Contains(w.Body.String(), "agency") {
			t.Fatalf("%s: %d %s", website.Domain, w.Code, w.Body.String())
		}
	}
}
