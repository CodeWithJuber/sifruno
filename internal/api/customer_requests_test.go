package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/customerrequests"
	"sifruno/internal/outmail"
)

// requestRig is the brand's rig: an admin, a reseller (agency) with a person
// it added (agency.helper) and a customer (bakery), and a customer of the
// admin's (cafe). All of them have the same website, which is the hardest
// case: nobody may learn of the others.
type requestRig struct {
	brandRig
	requests        *customerrequests.Store
	read, send, out string
}

func newRequestRig(t *testing.T) requestRig {
	t.Helper()
	r := requestRig{brandRig: newBrandRig(t)}
	var err error
	if r.requests, err = customerrequests.Open(filepath.Join(realTempDir(t), "customer-requests")); err != nil {
		t.Fatal(err)
	}
	if r.options.ResellerRequests, err = customerrequests.OpenResellers(filepath.Join(realTempDir(t), "reseller-requests")); err != nil {
		t.Fatal(err)
	}
	r.options.Requests = r.requests
	r.handler = New(r.options)
	r.read, r.send, r.out = sitePath(r.site, "requests"), sitePath(r.site, "request-send"), sitePath(r.site, "request-withdraw")
	return r
}

func requestBody(kind, text string) map[string]any { return map[string]any{"kind": kind, "text": text} }

func answerBody(state, note string, seen uint64) map[string]any {
	return map[string]any{"state": state, "note": note, "expected_revision": seen}
}

func requestsIn[T any](t *testing.T, raw string) (v T) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return v
}

func (r requestRig) mine(t *testing.T, p person) WebsiteRequests {
	t.Helper()
	return requestsIn[WebsiteRequests](t, r.must(t, p, "GET", r.read, nil))
}

func (r requestRig) all(t *testing.T) CustomerRequests {
	t.Helper()
	return requestsIn[CustomerRequests](t, r.must(t, r.admin, "GET", customerRequestsPath, nil))
}

func refused(t *testing.T, what string, w *httptest.ResponseRecorder, code int, words string) {
	t.Helper()
	if w.Code != code || !strings.Contains(w.Body.String(), words) {
		t.Errorf("%s: %d %s, want %d %q", what, w.Code, w.Body.String(), code, words)
	}
}

// The whole way: the customer asks, the admin reads and answers, the customer
// reads the answer, and the record of changes has the ids and no words.
func TestACustomerAsksAndTheAdminAnswers(t *testing.T) {
	r := newRequestRig(t)
	r.must(t, r.admin, "POST", "/api/v1/session/customers/cafe/people", map[string]any{"username": "cafe.ana", "name": "Ana"})
	if got := r.mine(t, r.cafe); !got.CanAsk || got.Items == nil || len(got.Items) != 0 {
		t.Fatalf("before the first: %+v", got)
	}
	sent := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.send, requestBody("disk", " 5 GB <b>more</b> ")))
	if len(sent.Items) != 1 || sent.Items[0].Text != "5 GB <b>more</b>" || sent.Items[0].State != "open" || sent.Items[0].SentBy != "cafe" || sent.Items[0].AnsweredAt != "" {
		t.Fatalf("sent: %+v", sent)
	}
	id, account := sent.Items[0].ID, r.site.AccountID
	wantEntry(t, r.newest(t), "customer:cafe", false, "send-website-request", map[string]string{"account_id": account, "domain": r.site.Domain, "request_id": id}, 200)
	// A second press is the same request.
	if again := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.send, requestBody("disk", "5 GB <b>more</b>"))); len(again.Items) != 1 {
		t.Fatalf("two presses: %+v", again)
	}

	all := r.all(t)
	want := CustomerRequest{WebsiteRequest: sent.Items[0], AccountID: account, Domain: r.site.Domain, Customer: "cafe", CustomerName: all.Items[0].CustomerName, CustomerThere: true, CustomerReads: true, Revision: 1}
	if all.Open != 1 || len(all.Items) != 1 || all.Items[0] != want {
		t.Fatalf("the admin reads %+v, want %+v", all, want)
	}
	answer := customerRequestsPath + "/" + id + "/answer"
	answered := requestsIn[CustomerRequest](t, r.must(t, r.admin, "POST", answer, answerBody("done", "You have 10 GB now.", 1)))
	if answered.State != "done" || answered.Revision != 2 || answered.AnsweredAt == "" {
		t.Fatalf("answered: %+v", answered)
	}
	e := r.newest(t)
	wantEntry(t, e, "local-operator", false, "answer-customer-request", map[string]string{"account_id": account, "domain": r.site.Domain, "request_id": id}, 200)
	if e.Variant != "done" {
		t.Fatalf("variant %q", e.Variant)
	}
	// Another admin had the page open.
	refused(t, "a second answer", r.ask(r.admin, "POST", answer, answerBody("declined", "No", 1)), 409, requestStale)
	// The same answer again, when the first one's reply was lost.
	if again := requestsIn[CustomerRequest](t, r.must(t, r.admin, "POST", answer, answerBody("done", "You have 10 GB now.", 1))); again != answered {
		t.Fatalf("the same answer again: %+v, want %+v", again, answered)
	}
	refused(t, "no revision", r.ask(r.admin, "POST", answer, map[string]any{"state": "done", "note": ""}), 422, "")
	got := r.mine(t, r.cafe)
	if len(got.Items) != 1 || got.Items[0].Note != "You have 10 GB now." || got.Items[0].State != "done" {
		t.Fatalf("the customer reads %+v", got)
	}
	// Who answered is the admins' own.
	if raw := r.must(t, r.cafe, "GET", r.read, nil); strings.Contains(raw, "answered_by") || strings.Contains(raw, "revision") {
		t.Fatalf("the customer reads too much: %s", raw)
	}
	refused(t, "withdraw an answered one", r.ask(r.cafe, "POST", r.out, map[string]any{"request_id": id}), 409, requestAnswered)

	second := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.send, requestBody("other", "private words"))).Items[0]
	if left := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.out, map[string]any{"request_id": second.ID})); len(left.Items) != 1 {
		t.Fatalf("after withdrawing: %+v", left)
	}
	wantEntry(t, r.newest(t), "customer:cafe", false, "withdraw-website-request", map[string]string{"account_id": account, "domain": r.site.Domain, "request_id": second.ID}, 200)
	refused(t, "answer a withdrawn one", r.ask(r.admin, "POST", customerRequestsPath+"/"+second.ID+"/answer", answerBody("done", "", 1)), 409, requestWithdrawn)
	r.store.Sync()
	record, err := filepath.Glob(filepath.Join(r.dir, "*"))
	if err != nil || len(record) == 0 {
		t.Fatal("no record of changes")
	}
	for _, file := range record {
		if raw, _ := os.ReadFile(file); strings.Contains(string(raw), "private words") || strings.Contains(string(raw), "10 GB") || strings.Contains(string(raw), "5 GB") {
			t.Fatalf("%s holds the customer's or the admin's words", file)
		}
	}
}

// Everyone here may open the same website; each customer learns of its own
// requests only, and the admin of none that is for a reseller.
func TestNobodyLearnsOfAnotherCustomersRequests(t *testing.T) {
	r := newRequestRig(t)
	mine := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.send, requestBody("php", "from the cafe"))).Items[0]
	theirs := requestsIn[WebsiteRequests](t, r.must(t, r.agency, "POST", r.send, requestBody("email", "from the agency"))).Items[0]

	// The reseller's person reads and withdraws the reseller's.
	if got := r.mine(t, r.helper); !got.CanAsk || len(got.Items) != 1 || got.Items[0].ID != theirs.ID {
		t.Fatalf("the reseller's person: %+v", got)
	}
	if got := r.mine(t, r.cafe); len(got.Items) != 1 || got.Items[0].ID != mine.ID {
		t.Fatalf("the cafe: %+v", got)
	}
	refused(t, "withdraw another customer's", r.ask(r.cafe, "POST", r.out, map[string]any{"request_id": theirs.ID}), 404, requestGone)
	refused(t, "withdraw none", r.ask(r.cafe, "POST", r.out, map[string]any{"request_id": strings.Repeat("d", 32)}), 404, requestGone)

	// The reseller's customer asks the reseller: the admin reads nothing of
	// it, and the customer no word of a reseller or of the admin.
	raw := r.must(t, r.bakery, "POST", r.send, requestBody("disk", "from the bakery"))
	own := requestsIn[WebsiteRequests](t, raw)
	if !own.CanAsk || len(own.Items) != 1 || own.Items[0].Text != "from the bakery" {
		t.Fatalf("the reseller's customer: %+v", own)
	}
	w := r.ask(r.bakery, "POST", r.out, map[string]any{"request_id": theirs.ID})
	refused(t, "the reseller's customer withdraws the reseller's", w, 404, requestGone)
	if said := strings.ToLower(raw + w.Body.String()); strings.Contains(said, "reseller") || strings.Contains(said, "agency") || strings.Contains(said, "admin") {
		t.Errorf("the customer is told of the host behind: %s", said)
	}

	// Another website is the one answer for what is not the customer's.
	for _, path := range []string{"requests", "request-send", "request-withdraw"} {
		method, body := "POST", any(map[string]any{})
		if path == "requests" {
			method, body = "GET", nil
		}
		if w := r.ask(r.cafe, method, "/api/v1/websites/sites/"+strings.Repeat("d", 32)+"/"+path, body); w.Code != 404 || problem(w) != "website_not_found" {
			t.Errorf("%s of another website: %d %s", path, w.Code, w.Body.String())
		}
	}
	// The admin's page is no customer's, a reseller's included.
	for who, p := range map[string]person{"cafe": r.cafe, "agency": r.agency, "helper": r.helper, "bakery": r.bakery} {
		if w := r.ask(p, "GET", customerRequestsPath, nil); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Errorf("%s reads all requests: %d %s", who, w.Code, w.Body.String())
		}
		if w := r.ask(p, "POST", customerRequestsPath+"/"+mine.ID+"/answer", answerBody("done", "", 1)); w.Code != 403 {
			t.Errorf("%s answers: %d", who, w.Code)
		}
	}
	if all := r.all(t); all.Open != 2 {
		t.Fatalf("something changed: %+v", all)
	}
}

func TestAnAdminSendsNothingInACustomersName(t *testing.T) {
	r := newRequestRig(t)
	sent := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.send, requestBody("disk", ""))).Items[0]
	refused(t, "an admin's own session reads", r.ask(r.admin, "GET", r.read, nil), 403, requestsAdminReads)
	refused(t, "an admin's own session sends", r.ask(r.admin, "POST", r.send, requestBody("disk", "")), 403, requestsAdminReads)

	r.must(t, r.admin, "POST", "/api/v1/session/view-as", map[string]string{"username": "cafe"})
	if got := r.mine(t, r.admin); !got.CanAsk || len(got.Items) != 1 {
		t.Fatalf("viewing as the customer: %+v", got)
	}
	refused(t, "viewing, send", r.ask(r.admin, "POST", r.send, requestBody("php", "")), 403, requestsViewing)
	refused(t, "viewing, withdraw", r.ask(r.admin, "POST", r.out, map[string]any{"request_id": sent.ID}), 403, requestsViewing)
	refused(t, "viewing, the admin's page", r.ask(r.admin, "GET", customerRequestsPath, nil), 403, "customer_not_allowed")
	r.must(t, r.admin, "POST", "/api/v1/session/view-as/end", map[string]string{})
	if all := r.all(t); all.Open != 1 {
		t.Fatalf("something changed: %+v", all)
	}
}

func TestNoTokenReachesRequests(t *testing.T) {
	r := newRequestRig(t)
	sent := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.send, requestBody("disk", ""))).Items[0]
	token := createToken(t, r.handler, r.admin.cookie, r.admin.csrf, "billing").Token
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", r.read, nil},
		{"POST", r.send, requestBody("disk", "x")},
		{"POST", r.out, map[string]any{"request_id": sent.ID}},
		{"GET", customerRequestsPath, nil},
		{"POST", customerRequestsPath + "/" + sent.ID + "/answer", answerBody("done", "", 1)},
		{"GET", myRequestsPath, nil},
		{"POST", myRequestsPath + "/" + sent.ID + "/answer", answerBody("done", "", 1)},
	} {
		// The gate itself refuses, before a handler is asked.
		if w := clientRequest(r.handler, false, c.method, c.path, token, c.body); w.Code != 403 || problem(w) == "" {
			t.Errorf("%s %s with a token: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
	}
	if all := r.all(t); all.Open != 1 {
		t.Fatalf("something changed: %+v", all)
	}
}

// Nobody signed in, no CSRF header, another origin, and bodies with a field
// too many.
func TestRequestGates(t *testing.T) {
	r := newRequestRig(t)
	sent := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.send, requestBody("disk", ""))).Items[0]
	answer := customerRequestsPath + "/" + sent.ID + "/answer"
	nobody := person{}
	for _, path := range []string{r.read, customerRequestsPath} {
		refused(t, "nobody reads "+path, r.ask(nobody, "GET", path, nil), 401, "")
	}
	for _, c := range []struct {
		who  person
		path string
		body map[string]any
	}{
		{r.cafe, r.send, requestBody("php", "")},
		{r.cafe, r.out, map[string]any{"request_id": sent.ID}},
		{r.admin, answer, answerBody("done", "", 1)},
	} {
		refused(t, "nobody, "+c.path, r.ask(nobody, "POST", c.path, c.body), 401, "")
		refused(t, "no CSRF header, "+c.path, r.ask(person{cookie: c.who.cookie}, "POST", c.path, c.body), 403, "")
		raw, _ := json.Marshal(c.body)
		q := httptest.NewRequest("POST", "http://127.0.0.1:8080"+c.path, strings.NewReader(string(raw)))
		q.RemoteAddr = "127.0.0.1:14000"
		q.Header.Set("Content-Type", "application/json")
		q.Header.Set("Origin", "https://evil.example.com")
		q.Header.Set("X-CSRF-Token", c.who.csrf)
		q.AddCookie(c.who.cookie)
		w := httptest.NewRecorder()
		r.handler.ServeHTTP(w, q)
		refused(t, "another origin, "+c.path, w, 403, "origin_not_allowed")
		more := map[string]any{"by": "someone"}
		for k, v := range c.body {
			more[k] = v
		}
		if w := r.ask(c.who, "POST", c.path, more); w.Code != 422 && w.Code != 400 {
			t.Errorf("a field too many, %s: %d %s", c.path, w.Code, w.Body.String())
		}
	}
	if w := r.ask(r.admin, "POST", customerRequestsPath, map[string]any{}); w.Code == 200 {
		t.Error("a POST to the list was taken")
	}
	if all := r.all(t); all.Open != 1 || len(all.Items) != 1 {
		t.Fatalf("something changed: %+v", all)
	}
}

func TestRequestRulesAndLimits(t *testing.T) {
	r := newRequestRig(t)
	for body, words := range map[string]string{
		`money|`:                              "Choose what you ask for. Nothing changed.",
		`other| `:                             "Write what you need. Nothing changed.",
		`disk|` + strings.Repeat("a", 1001):   "The text is 1001 letters long; it can be at most 1000.",
		`disk|` + strings.Repeat("a", 20<<10): "",
	} {
		kind, text, _ := strings.Cut(body, "|")
		if w := r.ask(r.cafe, "POST", r.send, requestBody(kind, text)); w.Code < 400 || w.Code >= 500 || !strings.Contains(w.Body.String(), words) {
			t.Errorf("%.20s: %d %s", body, w.Code, w.Body.String())
		}
	}
	// The longest text, every letter an escape of two halves.
	r.must(t, r.cafe, "POST", r.send, requestBody("other", strings.Repeat("😀", 1000)))
	r.must(t, r.cafe, "POST", r.send, requestBody("disk", ""))
	r.must(t, r.cafe, "POST", r.send, requestBody("php", ""))
	refused(t, "a fourth", r.ask(r.cafe, "POST", r.send, requestBody("email", "")), 409, requestTooManyOpen)
	// Another customer with the same website is not held back by them.
	r.must(t, r.agency, "POST", r.send, requestBody("email", ""))

	for range 7 {
		open := r.mine(t, r.cafe).Items[0]
		r.must(t, r.cafe, "POST", r.out, map[string]any{"request_id": open.ID})
		r.must(t, r.cafe, "POST", r.send, requestBody("email", ""))
	}
	r.must(t, r.cafe, "POST", r.out, map[string]any{"request_id": r.mine(t, r.cafe).Items[0].ID})
	refused(t, "an eleventh in a day", r.ask(r.cafe, "POST", r.send, requestBody("email", "")), 409, requestTooManyToday)
}

func TestRequestsOfADeletedWebsiteAndCustomer(t *testing.T) {
	r := newRequestRig(t)
	r.must(t, r.cafe, "POST", r.send, requestBody("disk", ""))
	r.must(t, r.admin, "POST", "/api/v1/session/customers/cafe/delete", map[string]any{})
	all := r.all(t)
	if all.Open != 1 || all.Items[0].CustomerThere || all.Items[0].CustomerReads || all.Items[0].Customer != "cafe" {
		t.Fatalf("an open request went with the login: %+v", all)
	}
	// A new login with the same name does not get the first one's. Logins keep
	// the second they were made in.
	time.Sleep(time.Second)
	r.cafe.cookie, r.cafe.csrf = customerSession(t, r.siteFixture, r.admin.cookie, r.admin.csrf, "cafe", loopback(r.siteFixture), r.site.AccountID)
	if got := r.mine(t, r.cafe); len(got.Items) != 0 {
		t.Fatalf("the new login reads the old one's: %+v", got)
	}
	forgetWebsite(r.options, r.site.AccountID)
	if all := r.all(t); len(all.Items) != 0 {
		t.Fatalf("the deleted website's requests stay: %+v", all)
	}
}

// A damaged file is said, and only an admin is told where it is.
func TestDamagedRequests(t *testing.T) {
	r := newRequestRig(t)
	if err := os.WriteFile(r.requests.Path(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	w := r.ask(r.admin, "GET", customerRequestsPath, nil)
	refused(t, "the admin", w, 503, requestsUnreadable)
	if !strings.Contains(w.Body.String(), "requests.json") {
		t.Errorf("the admin is not told the file: %s", w.Body.String())
	}
	for what, w := range map[string]*httptest.ResponseRecorder{"read": r.ask(r.cafe, "GET", r.read, nil), "send": r.ask(r.cafe, "POST", r.send, requestBody("disk", ""))} {
		refused(t, "the customer: "+what, w, 503, requestsNotNow)
		if strings.Contains(w.Body.String(), "requests.json") {
			t.Errorf("the customer is told the file: %s", w.Body.String())
		}
	}
	r.options.Requests = nil
	r.handler = New(r.options)
	refused(t, "no store, admin", r.ask(r.admin, "GET", customerRequestsPath, nil), 503, requestsNoStore)
	refused(t, "no store, customer", r.ask(r.cafe, "GET", r.read, nil), 503, requestsNotNow)
}

// The page keeps the last answers, not the answers to what was sent last.
func TestTheAnswerToAnOldRequestIsShown(t *testing.T) {
	r := newRequestRig(t)
	old := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.send, requestBody("other", "the hard one"))).Items[0]
	at := time.Now()
	for range lastAnswered + 1 {
		x := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.send, requestBody("disk", ""))).Items[0]
		// Times are kept to the second.
		at = at.Add(time.Second)
		if _, err := r.requests.Answer(x.ID, "done", "", "admin", false, 1, at); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.requests.Answer(old.ID, "declined", "Sorry", "admin", false, 1, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got := r.mine(t, r.cafe).Items
	if len(got) != lastAnswered || got[len(got)-1].ID != old.ID || got[len(got)-1].Note != "Sorry" {
		t.Fatalf("%+v", got)
	}
}

// A customer without the website any more does not read the answer, and the
// admin is told.
func TestRequestOfAWebsiteTakenOffItsCustomer(t *testing.T) {
	r := newRequestRig(t)
	r.must(t, r.cafe, "POST", r.send, requestBody("disk", ""))
	makeSite(t, r.options.Wizard, "other.example.com", "8.3")
	sites := decodeSites(t, []byte(r.must(t, r.admin, "GET", "/api/v1/websites/sites", nil)))
	other := sites[slices.IndexFunc(sites, func(s Website) bool { return s.Domain == "other.example.com" })]
	r.must(t, r.admin, "POST", "/api/v1/session/customers/cafe/websites", map[string]any{"websites": []string{other.AccountID}})
	if all := r.all(t); all.Open != 1 || !all.Items[0].CustomerThere || all.Items[0].CustomerReads {
		t.Fatalf("%+v", all)
	}
}

// The admin has the answer emailed; what it reads names the address only while
// the customer can read the answer, and the customer learns of none of it.
func TestAnAnswerIsEmailedWhenTheAdminAsks(t *testing.T) {
	r := newRequestRig(t)
	ms, err := outmail.Open(filepath.Join(realTempDir(t), "outmail"))
	if err != nil {
		t.Fatal(err)
	}
	if r.all(t).MailSet {
		t.Fatal("no account is saved")
	}
	r.options.Outmail = outmail.NewMailer(ms)
	r.handler = New(r.options)
	r.must(t, r.admin, "POST", outgoingEmailPath, accountBody(0))
	r.must(t, r.admin, "POST", "/api/v1/session/customers/cafe/profile", map[string]string{"name": "Cafe", "email": "cafe@example.test"})
	sent := requestsIn[WebsiteRequests](t, r.must(t, r.cafe, "POST", r.send, requestBody("disk", ""))).Items[0]
	all := r.all(t)
	if !all.MailSet || all.Items[0].Email != "cafe@example.test" || all.Items[0].Told != "" {
		t.Fatalf("the admin reads %+v", all)
	}
	answer := answerBody("done", "", 1)
	answer["email"] = "yes"
	refused(t, "email is true or false", r.ask(r.admin, "POST", customerRequestsPath+"/"+sent.ID+"/answer", answer), 422, "")
	answer["email"] = true
	if got := requestsIn[CustomerRequest](t, r.must(t, r.admin, "POST", customerRequestsPath+"/"+sent.ID+"/answer", answer)); got.Told != "waiting" || got.Revision != 2 {
		t.Fatalf("answered: %+v", got)
	}
	if raw := r.must(t, r.cafe, "GET", r.read, nil); strings.Contains(raw, "told") || strings.Contains(raw, "email") || strings.Contains(raw, "@") {
		t.Fatalf("the customer reads too much: %s", raw)
	}

	asked, err := r.requests.All(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	to, found := RequestReader(r.options.Operator, asked[0].Website, asked[0].Customer)
	if !found || to.Address != "cafe@example.test" || to.Name != "Cafe" {
		t.Fatalf("goes to %+v %v", to, found)
	}
	// An earlier login of that name, and a website it does not have.
	before := asked[0].Customer
	before.Since = before.Since.Add(-time.Hour)
	if to, found := RequestReader(r.options.Operator, asked[0].Website, before); found {
		t.Errorf("an earlier login: %+v", to)
	}
	if to, found := RequestReader(r.options.Operator, strings.Repeat("d", 32), asked[0].Customer); found {
		t.Errorf("another website: %+v", to)
	}
	// Its sign-in is off: it reads nothing, so nothing is sent.
	r.must(t, r.admin, "POST", "/api/v1/session/customers/cafe/state", map[string]any{"disabled": true})
	if got := r.all(t).Items[0]; got.Email != "" {
		t.Fatalf("with its sign-in off: %+v", got)
	}
}
