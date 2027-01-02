package api

import (
	"strings"
	"testing"
)

func (r requestRig) asked(t *testing.T, p person) CustomerRequests {
	t.Helper()
	return requestsIn[CustomerRequests](t, r.must(t, p, "GET", myRequestsPath, nil))
}

// The whole way: a reseller's customer asks, the reseller reads and answers,
// the customer reads the answer, and the admin's page has none of it.
func TestAResellersCustomerAsksAndTheResellerAnswers(t *testing.T) {
	r := newRequestRig(t)
	if got := r.asked(t, r.agency); got.Open != 0 || got.Items == nil || len(got.Items) != 0 || got.MailSet {
		t.Fatalf("before the first: %+v", got)
	}
	sent := requestsIn[WebsiteRequests](t, r.must(t, r.bakery, "POST", r.send, requestBody("disk", "private words"))).Items[0]
	wantEntry(t, r.newest(t), "customer:bakery", false, "send-website-request", map[string]string{"account_id": r.site.AccountID, "domain": r.site.Domain, "request_id": sent.ID}, 200)
	got := r.asked(t, r.agency)
	want := CustomerRequest{WebsiteRequest: sent, AccountID: r.site.AccountID, Domain: r.site.Domain, Customer: "bakery", CustomerThere: true, CustomerReads: true, Revision: 1}
	if got.Open != 1 || len(got.Items) != 1 || got.Items[0] != want {
		t.Fatalf("the reseller reads %+v, want %+v", got, want)
	}
	if all := r.all(t); all.Open != 0 || len(all.Items) != 0 {
		t.Fatalf("the admin reads %+v", all)
	}
	answer := myRequestsPath + "/" + sent.ID + "/answer"
	// The admin's own route does not know it, and its email is not the
	// reseller's to ask for.
	refused(t, "the admin answers", r.ask(r.admin, "POST", customerRequestsPath+"/"+sent.ID+"/answer", answerBody("done", "", 1)), 404, requestGone)
	with := answerBody("done", "", 1)
	with["email"] = true
	if w := r.ask(r.agency, "POST", answer, with); w.Code != 400 && w.Code != 422 {
		t.Errorf("an answer with email: %d %s", w.Code, w.Body.String())
	}
	refused(t, "no revision", r.ask(r.agency, "POST", answer, map[string]any{"state": "done", "note": ""}), 422, "")
	answered := requestsIn[CustomerRequest](t, r.must(t, r.agency, "POST", answer, answerBody("declined", "Not now.", 1)))
	if answered.State != "declined" || answered.AnsweredBy != "agency" || answered.Revision != 2 || answered.Told != "" {
		t.Fatalf("answered: %+v", answered)
	}
	e := r.newest(t)
	wantEntry(t, e, "customer:agency", false, "answer-my-customer-request", map[string]string{"account_id": r.site.AccountID, "domain": r.site.Domain, "request_id": sent.ID}, 200)
	if e.Variant != "declined" {
		t.Fatalf("variant %q", e.Variant)
	}
	refused(t, "a second answer", r.ask(r.agency, "POST", answer, answerBody("done", "", 1)), 409, requestStale)
	raw := r.must(t, r.bakery, "GET", r.read, nil)
	if mine := requestsIn[WebsiteRequests](t, raw); len(mine.Items) != 1 || mine.Items[0].Note != "Not now." || strings.Contains(raw, "agency") {
		t.Fatalf("the customer reads %s", raw)
	}
}

// The customer reads who answers it: the reseller's brand, never the server's
// name while the reseller has none. A reseller that is turned off reads
// nothing, so nothing can be sent to it; what was asked stays to be read.
func TestWhoAResellersCustomerAsks(t *testing.T) {
	r := newRequestRig(t)
	r.must(t, r.admin, "POST", hostContactPath, map[string]any{"name": "Server Co", "email": "", "phone": "", "url": "", "expected_revision": 0})
	for who, c := range map[string]struct {
		p    person
		want string
	}{"the admin's customer": {r.cafe, "Server Co"}, "the reseller": {r.agency, "Server Co"}, "the reseller's customer": {r.bakery, ""}} {
		if got := r.mine(t, c.p); got.Host != c.want || !got.CanAsk {
			t.Errorf("%s: %+v, want %q", who, got, c.want)
		}
	}
	r.must(t, r.admin, "POST", serverBrandPath, brandSave("Server Brand", "", 0))
	if got := [2]string{r.mine(t, r.cafe).Host, r.mine(t, r.bakery).Host}; got != [2]string{"Server Brand", ""} {
		t.Errorf("with the server's brand: %q", got)
	}
	r.must(t, r.agency, "POST", myBrandPath, brandSave("Agency Web", "", 0))
	if got := r.mine(t, r.bakery).Host; got != "Agency Web" {
		t.Errorf("with the reseller's brand: %q", got)
	}
	r.must(t, r.bakery, "POST", r.send, requestBody("disk", ""))
	r.must(t, r.admin, "POST", "/api/v1/session/customers/agency/state", map[string]bool{"disabled": true})
	if got := r.mine(t, r.bakery); got.CanAsk || len(got.Items) != 1 {
		t.Errorf("while the reseller is off: %+v", got)
	}
	refused(t, "sending then", r.ask(r.bakery, "POST", r.send, requestBody("php", "")), 403, requestsOtherHost)
	r.must(t, r.admin, "POST", "/api/v1/session/customers/agency/state", map[string]bool{"disabled": false})
	if got := r.mine(t, r.bakery); !got.CanAsk || len(got.Items) != 1 {
		t.Errorf("on again: %+v", got)
	}
}

// Only the reseller's own login has the list: no customer, no person it
// added, not the admin's session, and an admin viewing as it reads alone.
func TestOnlyTheResellerAnswersItsCustomers(t *testing.T) {
	r := newRequestRig(t)
	// Another reseller with the same website.
	r.must(t, r.admin, "POST", "/api/v1/session/customers/cafe/reseller", map[string]int{"customers": 5})
	sent := requestsIn[WebsiteRequests](t, r.must(t, r.bakery, "POST", r.send, requestBody("disk", ""))).Items[0]
	answer := myRequestsPath + "/" + sent.ID + "/answer"
	if got := r.asked(t, r.cafe); len(got.Items) != 0 {
		t.Fatalf("another reseller reads %+v", got)
	}
	refused(t, "another reseller answers", r.ask(r.cafe, "POST", answer, answerBody("done", "", 1)), 404, requestGone)
	for who, c := range map[string]struct {
		p    person
		says string
	}{"the customer": {r.bakery, myRequestsNone}, "the person": {r.helper, myRequestsPerson}, "the admin": {r.admin, myRequestsAdmin}} {
		refused(t, who+" reads", r.ask(c.p, "GET", myRequestsPath, nil), 403, c.says)
		refused(t, who+" answers", r.ask(c.p, "POST", answer, answerBody("done", "", 1)), 403, c.says)
	}
	r.must(t, r.admin, "POST", "/api/v1/session/view-as", map[string]string{"username": "agency"})
	if got := r.asked(t, r.admin); got.Open != 1 {
		t.Fatalf("viewing as the reseller: %+v", got)
	}
	refused(t, "viewing, answer", r.ask(r.admin, "POST", answer, answerBody("done", "", 1)), 403, myRequestsViewing)
	r.must(t, r.admin, "POST", "/api/v1/session/view-as/end", map[string]string{})
	// Not signed in, and without the CSRF header.
	if w := r.ask(person{}, "GET", myRequestsPath, nil); w.Code != 401 {
		t.Errorf("nobody reads: %d", w.Code)
	}
	if w := r.ask(person{cookie: r.agency.cookie}, "POST", answer, answerBody("done", "", 1)); w.Code != 403 {
		t.Errorf("without CSRF: %d", w.Code)
	}
	if got := r.asked(t, r.agency); got.Open != 1 {
		t.Fatalf("something changed: %+v", got)
	}
	// A reseller that is one no longer has no list, and an old Sifruno's
	// options without the store tell a customer nothing of it.
	r.options.ResellerRequests = nil
	r.handler = New(r.options)
	refused(t, "no store", r.ask(r.bakery, "GET", r.read, nil), 503, requestsNotNow)
}
