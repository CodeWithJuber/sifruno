package operator

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const peoplePath = "/api/v1/session/people"

func personPath(username, action string) string { return peoplePath + "/" + username + "/" + action }

// peopleRig is a panel where the customer bakery (siteA, siteB) and another,
// cafe, are set up and signed in, and an admin is.
type peopleRig struct {
	m      *Manager
	h      http.Handler
	clock  *customerClock
	admin  person
	bakery person
	cafe   person
}

func peopleFixture(t *testing.T) *peopleRig {
	t.Helper()
	m, h, clock, cookie, csrf := customerFixture(t)
	f := &peopleRig{m: m, h: h, clock: clock, admin: person{cookie: cookie, csrf: csrf}}
	f.bakery = f.setUp(t, "bakery", linkToken(t, createLogin(t, h, cookie, csrf, "bakery", siteA, siteB).SetupLink))
	f.cafe = f.setUp(t, "cafe", linkToken(t, createLogin(t, h, cookie, csrf, "cafe", siteC).SetupLink))
	return f
}

const siteC = "cccccccccccccccccccccccccccccccc"

func (f *peopleRig) setUp(t *testing.T, username, token string) person {
	t.Helper()
	secret, cookie, s := setUpCustomer(t, f.h, token, f.clock.now)
	if s.Username != username || s.Role != "customer" {
		t.Fatalf("the link set up %+v, want %s", s, username)
	}
	return person{name: username, password: customerPassword, secret: secret, cookie: cookie, csrf: s.CSRFToken}
}

func (f *peopleRig) code(t *testing.T, p person) string {
	t.Helper()
	f.clock.now = f.clock.now.Add(30 * time.Second)
	return codeAt(t, p.secret, f.clock.now)
}

// act makes a change with p's password and a fresh code. name is sent only
// with a new person.
func (f *peopleRig) act(t *testing.T, p person, username, action, name string) *httptest.ResponseRecorder {
	t.Helper()
	refillLoginBuckets(f.m)
	body := map[string]string{"current_password": p.password, "totp_code": f.code(t, p)}
	if action == "add" {
		body["name"] = name
	}
	return opRequest(f.h, "POST", personPath(username, action), jsonBody(body), p.cookie, p.csrf)
}

// add is a person bakery added, set up and signed in.
func (f *peopleRig) add(t *testing.T, username, name string) person {
	t.Helper()
	w := f.act(t, f.bakery, username, "add", name)
	if w.Code != 200 {
		t.Fatalf("add %s: %d %s", username, w.Code, w.Body.String())
	}
	out := decodeBody[PersonSetupLink](t, w.Body.Bytes())
	if out.Username != username || out.Name != name || out.Setup != "pending" || out.Disabled || !out.SetupExpiresAt.Equal(f.clock.now.Add(24*time.Hour)) {
		t.Fatalf("add %s: %+v", username, out)
	}
	return f.setUp(t, username, linkToken(t, out.SetupLink))
}

func (f *peopleRig) asAdmin(path, body string) *httptest.ResponseRecorder {
	return opRequest(f.h, "POST", "/api/v1/session/customers/"+path, body, f.admin.cookie, f.admin.csrf)
}

func (f *peopleRig) people(t *testing.T, p person) []CustomerPerson {
	t.Helper()
	w := opRequest(f.h, "GET", peoplePath, "", p.cookie, "")
	if w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	out := decodeBody[CustomerPeople](t, w.Body.Bytes())
	if out.Capacity != 10 || out.Items == nil {
		t.Fatalf("list: %+v", out)
	}
	return out.Items
}

func (f *peopleRig) signedIn(p person) bool { return sessionState(f.h, p.cookie) == signedIn }

// A person a customer added signs in with its own password, reaches exactly
// the customer's websites as they are at that moment, and acts under its own
// name.
func TestACustomerAddsAPerson(t *testing.T) {
	f := peopleFixture(t)
	if l := f.people(t, f.bakery); len(l) != 0 {
		t.Fatalf("before: %+v", l)
	}
	ali := f.add(t, "bakery.ali", "Ali at the till")
	if l := f.people(t, f.bakery); len(l) != 1 || l[0].Username != "bakery.ali" || l[0].Name != "Ali at the till" || l[0].Setup != "done" {
		t.Fatalf("list: %+v", l)
	}
	if l := f.people(t, f.cafe); len(l) != 0 {
		t.Fatalf("another customer reads %+v", l)
	}
	p, restricted, ok := scopeOf(f.m, ali.cookie)
	if !restricted || !ok || p.Actor != "customer:bakery.ali" || p.Customer != "bakery" || p.Login != "bakery.ali" || !slices.Equal(p.Websites, []string{siteA, siteB}) {
		t.Fatalf("the person acts as %+v", p)
	}
	if p, _, _ := scopeOf(f.m, f.bakery.cookie); p.Customer != "bakery" || p.Login != "bakery" {
		t.Fatalf("the customer acts as %+v", p)
	}
	if s := decodeBody[Session](t, opRequest(f.h, "GET", "/api/v1/session", "", ali.cookie, "").Body.Bytes()); !s.Person || s.Role != "customer" || s.Username != "bakery.ali" {
		t.Fatalf("the person's session: %+v", s)
	}
	if s := decodeBody[Session](t, opRequest(f.h, "GET", "/api/v1/session", "", f.bakery.cookie, "").Body.Bytes()); s.Person {
		t.Fatalf("the customer's session: %+v", s)
	}

	// The websites are the customer's as they are now: given, and taken.
	if w := f.asAdmin("bakery/websites", jsonBody(map[string]any{"websites": []string{siteB}})); w.Code != 200 {
		t.Fatalf("websites: %d %s", w.Code, w.Body.String())
	}
	if p, _, ok := scopeOf(f.m, ali.cookie); !ok || p.Owns(siteA) || !p.Owns(siteB) {
		t.Fatalf("after the change: %+v", p)
	}
	if err := f.m.ForgetWebsite(siteB); err != nil {
		t.Fatal(err)
	}
	if p, _, ok := scopeOf(f.m, ali.cookie); !ok || len(p.Websites) != 0 {
		t.Fatalf("after the website went: %+v", p)
	}

	// Its own login is its own: it signs in again, changes its password, and
	// survives a restart of the panel.
	refillLoginBuckets(f.m)
	if w := customerSignIn(f.h, "bakery.ali", customerPassword, f.code(t, ali)); w.Code != 200 {
		t.Fatalf("sign in: %d %s", w.Code, w.Body.String())
	}
	w := opRequest(f.h, "POST", "/api/v1/session/password", jsonBody(map[string]string{"current_password": customerPassword, "totp_code": f.code(t, ali), "new_password": "another long password"}), ali.cookie, ali.csrf)
	if w.Code != 200 {
		t.Fatalf("change the password: %d %s", w.Code, w.Body.String())
	}
	again, err := Open(f.m.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.customers.Load().people("bakery", f.clock.now); len(got) != 1 || got[0].Username != "bakery.ali" {
		t.Fatalf("after a restart: %+v", got)
	}
}

// Only the customer's own login adds and removes: not a person it added, not
// another customer, not an admin viewing the panel as it, and not a session
// without the password and code.
func TestOnlyTheCustomersOwnLoginChangesItsPeople(t *testing.T) {
	f := peopleFixture(t)
	ali := f.add(t, "bakery.ali", "")
	proof := func(p person) map[string]string {
		return map[string]string{"current_password": p.password, "totp_code": f.code(t, p)}
	}
	for _, action := range []string{"add", "setup-link", "remove"} {
		refusedWith(t, "a person: "+action, f.act(t, ali, "bakery.eve", action, ""), 403, "main_login_only")
	}
	if w := opRequest(f.h, "GET", peoplePath, "", ali.cookie, ""); w.Code != 403 || problemCode(t, w.Body.Bytes()) != "main_login_only" {
		t.Fatalf("a person lists: %d", w.Code)
	}
	refusedWith(t, "another customer resets", f.act(t, f.cafe, "bakery.ali", "setup-link", ""), 404, "person_not_found")
	refusedWith(t, "another customer removes", f.act(t, f.cafe, "bakery.ali", "remove", ""), 404, "person_not_found")
	refusedWith(t, "another customer adds", f.act(t, f.cafe, "bakery.eve", "add", ""), 422, "invalid_username")
	refusedWith(t, "the customer resets itself this way", f.act(t, f.bakery, "bakery", "setup-link", ""), 404, "person_not_found")
	refusedWith(t, "the customer resets another", f.act(t, f.bakery, "cafe", "setup-link", ""), 404, "person_not_found")
	if w := opRequest(f.h, "GET", peoplePath, "", f.admin.cookie, ""); w.Code != 403 || problemCode(t, w.Body.Bytes()) != "customer_only" {
		t.Fatalf("an admin lists: %d", w.Code)
	}
	opRequest(f.h, "POST", "/api/v1/session/view-as", `{"username":"bakery"}`, f.admin.cookie, f.admin.csrf)
	for _, r := range []struct{ method, path string }{{"GET", peoplePath}, {"POST", personPath("bakery.eve", "add")}, {"POST", personPath("bakery.ali", "remove")}} {
		body := ""
		if r.method == "POST" {
			body = jsonBody(proof(f.bakery))
		}
		if w := opRequest(f.h, r.method, r.path, body, f.admin.cookie, f.admin.csrf); w.Code != 403 || problemCode(t, w.Body.Bytes()) != "admin_only" {
			t.Fatalf("%s %s while viewing: %d", r.method, r.path, w.Code)
		}
	}
	opRequest(f.h, "POST", "/api/v1/session/view-as/end", `{}`, f.admin.cookie, f.admin.csrf)

	// The proof is the customer's own, and is used up.
	post := func(body map[string]string, csrf string) *httptest.ResponseRecorder {
		refillLoginBuckets(f.m)
		return opRequest(f.h, "POST", personPath("bakery.eve", "add"), jsonBody(body), f.bakery.cookie, csrf)
	}
	refusedWith(t, "no proof", post(map[string]string{"name": "Eve"}, f.bakery.csrf), 400, "invalid_request")
	refusedWith(t, "no code", post(map[string]string{"current_password": customerPassword}, f.bakery.csrf), 400, "invalid_request")
	wrong := proof(f.bakery)
	wrong["current_password"] = "not the right password"
	refusedWith(t, "a wrong password", post(wrong, f.bakery.csrf), 422, "invalid_credentials")
	refusedWith(t, "another login's code", post(proof(f.cafe), f.bakery.csrf), 422, "invalid_credentials")
	refusedWith(t, "no CSRF", post(proof(f.bakery), ""), 403, "csrf_invalid")
	good := proof(f.bakery)
	if w := post(good, f.bakery.csrf); w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	refillLoginBuckets(f.m)
	refusedWith(t, "the same code again", opRequest(f.h, "POST", personPath("bakery.eve", "remove"), jsonBody(good), f.bakery.cookie, f.bakery.csrf), 422, "invalid_credentials")
	if l := f.people(t, f.bakery); len(l) != 2 {
		t.Fatalf("after the refusals: %+v", l)
	}
	for i := 0; i < 5; i++ {
		opRequest(f.h, "POST", personPath("bakery.eve", "remove"), jsonBody(wrong), f.bakery.cookie, f.bakery.csrf)
	}
	refusedWith(t, "a sixth try", opRequest(f.h, "POST", personPath("bakery.eve", "remove"), jsonBody(proof(f.bakery)), f.bakery.cookie, f.bakery.csrf), 429, "rate_limited")
}

// A person's name starts with the customer's, so no try tells which other
// usernames exist, and there is room for ten.
func TestPeoplesNamesAndTheirNumber(t *testing.T) {
	f := peopleFixture(t)
	for _, name := range []string{"ali", "admin", "cafe", "cafe.ali", "bakery", "bakery.", "bakery.a", "bakery.Ali", "bakery..ali", "bakery.a.b", "bakery.-ali", "bakery." + strings.Repeat("a", 26), "bakery.al%20i"} {
		w := f.act(t, f.bakery, name, "add", "")
		if w.Code != 422 || problemCode(t, w.Body.Bytes()) != "invalid_username" || !strings.Contains(w.Body.String(), "bakery. and what you choose") {
			t.Fatalf("%q: %d %s", name, w.Code, w.Body.String())
		}
	}
	refusedWith(t, "a name with a line break", f.act(t, f.bakery, "bakery.ali", "add", "Ali\nadmin"), 422, "invalid_name")
	createLogin(t, f.h, f.admin.cookie, f.admin.csrf, "bakery.old", siteC)
	refusedWith(t, "a name an admin gave to a customer", f.act(t, f.bakery, "bakery.old", "add", ""), 409, "username_taken")
	refusedWith(t, "that customer is not the bakery's to remove", f.act(t, f.bakery, "bakery.old", "remove", ""), 404, "person_not_found")
	for i := 0; i < 10; i++ {
		if w := f.act(t, f.bakery, fmt.Sprintf("bakery.p%d", i), "add", ""); w.Code != 200 {
			t.Fatalf("person %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	refusedWith(t, "the same name again", f.act(t, f.bakery, "bakery.p1", "add", ""), 409, "username_taken")
	refusedWith(t, "an eleventh", f.act(t, f.bakery, "bakery.p10", "add", ""), 409, "people_limit")
	if w := f.act(t, f.bakery, "bakery.p1", "remove", ""); w.Code != 200 {
		t.Fatalf("remove: %d %s", w.Code, w.Body.String())
	}
	if w := f.act(t, f.bakery, "bakery.p10", "add", ""); w.Code != 200 {
		t.Fatalf("after one went: %d %s", w.Code, w.Body.String())
	}
}

// Whatever ends a login ends it at once: a new link, a removal, and turning
// off or removing the customer, which stops everyone it added.
func TestAPersonsLoginEndsAtOnce(t *testing.T) {
	f := peopleFixture(t)
	ali, eve := f.add(t, "bakery.ali", ""), f.add(t, "bakery.eve", "")
	signIn := func(p person) int {
		refillLoginBuckets(f.m)
		return customerSignIn(f.h, p.name, p.password, f.code(t, p)).Code
	}

	w := f.act(t, f.bakery, "bakery.ali", "setup-link", "")
	if w.Code != 200 || f.signedIn(ali) || !f.signedIn(eve) || !f.signedIn(f.bakery) || signIn(ali) != 401 {
		t.Fatalf("a new link: %d %s", w.Code, w.Body.String())
	}
	ali = f.setUp(t, "bakery.ali", linkToken(t, decodeBody[PersonSetupLink](t, w.Body.Bytes()).SetupLink))

	// The customer turned off: nobody of it signs in or acts, no link of it
	// works, and all are back when it is turned on.
	pending := linkToken(t, decodeBody[PersonSetupLink](t, f.act(t, f.bakery, "bakery.new", "add", "").Body.Bytes()).SetupLink)
	begin := func() int {
		return opRequest(f.h, "POST", "/api/v1/session/customer-setup/begin", jsonBody(map[string]string{"token": pending}), nil, "").Code
	}
	if begin() != 200 {
		t.Fatal("the link must work")
	}
	if w := f.asAdmin("bakery/state", `{"disabled":true}`); w.Code != 200 {
		t.Fatalf("turn off: %d %s", w.Code, w.Body.String())
	}
	if f.signedIn(ali) || f.signedIn(eve) || f.signedIn(f.bakery) || signIn(ali) != 401 || begin() != 404 {
		t.Fatal("someone of a customer that is turned off still gets in")
	}
	if w := opRequest(f.h, "POST", "/api/v1/session/customer-setup/finish", jsonBody(map[string]string{"token": pending, "password": customerPassword, "totp_code": "123456"}), nil, ""); w.Code != 404 {
		t.Fatalf("finish a setup begun before: %d", w.Code)
	}
	if !f.signedIn(f.cafe) {
		t.Fatal("another customer was signed out")
	}
	f.asAdmin("bakery/state", `{"disabled":false}`)
	if signIn(ali) != 200 || begin() != 200 {
		t.Fatal("turned on again, all must be back")
	}

	// One person turned off by the admin: the customer sees it, and a new link
	// does not turn it on.
	if w := f.asAdmin("bakery.eve/state", `{"disabled":true}`); w.Code != 200 || decodeBody[CustomerLogin](t, w.Body.Bytes()).Of != "bakery" {
		t.Fatalf("turn a person off: %d %s", w.Code, w.Body.String())
	}
	f.bakery.cookie, f.bakery.csrf = signInAs(t, f.h, "bakery", customerPassword, f.code(t, f.bakery))
	w = f.act(t, f.bakery, "bakery.eve", "setup-link", "")
	if out := decodeBody[PersonSetupLink](t, w.Body.Bytes()); w.Code != 200 || !out.Disabled {
		t.Fatalf("a link for one turned off: %d %+v", w.Code, out)
	} else if w := opRequest(f.h, "POST", "/api/v1/session/customer-setup/begin", jsonBody(map[string]string{"token": linkToken(t, out.SetupLink)}), nil, ""); w.Code != 404 {
		t.Fatalf("the link of one turned off: %d", w.Code)
	}

	refillLoginBuckets(f.m)
	ali.cookie, ali.csrf = signInAs(t, f.h, ali.name, ali.password, f.code(t, ali))
	if w := f.act(t, f.bakery, "bakery.ali", "remove", ""); w.Code != 200 || decodeBody[CustomerPerson](t, w.Body.Bytes()).Username != "bakery.ali" {
		t.Fatalf("remove: %d %s", w.Code, w.Body.String())
	}
	if f.signedIn(ali) || signIn(ali) != 401 || !f.signedIn(f.bakery) {
		t.Fatal("a removed person still gets in, or the customer was signed out")
	}

	// Removing the customer removes everyone it added.
	last := f.add(t, "bakery.last", "")
	if w := f.asAdmin("bakery/delete", `{}`); w.Code != 200 || len(decodeBody[CustomerLogin](t, w.Body.Bytes()).People) != 3 {
		t.Fatalf("remove the customer: %d %s", w.Code, w.Body.String())
	}
	if f.signedIn(last) || f.signedIn(f.bakery) || len(f.m.customers.Load().Customers) != 1 {
		t.Fatalf("left: %+v", f.m.customers.Load())
	}
}

// An admin sees each customer with its people, adds one, and changes one with
// the routes for a customer login; it gives a person no websites and does not
// view the panel as one.
func TestAnAdminKeepsACustomersPeople(t *testing.T) {
	f := peopleFixture(t)
	w := f.asAdmin("bakery/people", `{"username":"bakery.ali","name":" Ali "}`)
	out := decodeBody[PersonSetupLink](t, w.Body.Bytes())
	if w.Code != 200 || out.Username != "bakery.ali" || out.Name != "Ali" || out.Setup != "pending" {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	ali := f.setUp(t, "bakery.ali", linkToken(t, out.SetupLink))
	f.add(t, "bakery.eve", "")
	list := decodeBody[CustomerLoginList](t, opRequest(f.h, "GET", "/api/v1/session/customers", "", f.admin.cookie, "").Body.Bytes())
	if len(list.Items) != 2 || list.Items[0].Username != "bakery" || len(list.Items[0].People) != 2 || list.Items[0].People[0].Username != "bakery.ali" || list.Items[1].People == nil || len(list.Items[1].People) != 0 {
		t.Fatalf("list: %+v", list)
	}
	refusedWith(t, "a name that is not the customer's", f.asAdmin("bakery/people", `{"username":"ali"}`), 422, "invalid_username")
	refusedWith(t, "a name that is taken", f.asAdmin("bakery/people", `{"username":"bakery.ali"}`), 409, "username_taken")
	refusedWith(t, "a person of a person", f.asAdmin("bakery.ali/people", `{"username":"bakery.ali.two"}`), 409, "customers_person")
	refusedWith(t, "no such customer", f.asAdmin("nobody/people", `{"username":"nobody.ali"}`), 404, "customer_not_found")
	refusedWith(t, "websites for a person", f.asAdmin("bakery.ali/websites", jsonBody(map[string]any{"websites": []string{siteC}})), 409, "customers_person")
	refusedWith(t, "viewing as a person", opRequest(f.h, "POST", "/api/v1/session/view-as", `{"username":"bakery.ali"}`, f.admin.cookie, f.admin.csrf), 404, "customer_not_found")
	refusedWith(t, "a customer adds to itself this way", opRequest(f.h, "POST", "/api/v1/session/customers/bakery/people", `{"username":"bakery.x1"}`, f.bakery.cookie, f.bakery.csrf), 403, "admin_only")
	if w := f.asAdmin("bakery.ali/profile", `{"name":"Ali B","email":""}`); w.Code != 200 || f.people(t, f.bakery)[0].Name != "Ali B" {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	// A new link for the customer leaves its people their logins; one for a
	// person ends that person's.
	if w := f.asAdmin("bakery/setup-link", `{}`); w.Code != 200 || !f.signedIn(ali) {
		t.Fatalf("reset the customer: %d %s", w.Code, w.Body.String())
	}
	if w := f.asAdmin("bakery.ali/setup-link", `{}`); w.Code != 200 || f.signedIn(ali) {
		t.Fatalf("reset a person: %d %s", w.Code, w.Body.String())
	}
	if w := f.asAdmin("bakery.ali/delete", `{}`); w.Code != 200 || len(decodeBody[CustomerLogin](t, w.Body.Bytes()).People) != 0 {
		t.Fatalf("remove a person: %d %s", w.Code, w.Body.String())
	}
	if c := f.m.customers.Load(); len(c.Customers) != 3 {
		t.Fatalf("left: %+v", c)
	}
}

// A website's sign-in link, and a billing system's login, are the customer's
// own: neither ever becomes one of its people.
func TestLinksForAWebsiteOpenTheCustomersOwnLogin(t *testing.T) {
	f := peopleFixture(t)
	f.m.SetPublicAddress("https://panel.example.com:2083")
	f.add(t, "bakery.ali", "")
	link, err := f.m.MintSignInLink(siteA, "")
	if err != nil {
		t.Fatal(err)
	}
	grant, ok := f.m.takeSignInLink(link.URL[strings.Index(link.URL, "#")+1:])
	if !ok || grant.username != "bakery" {
		t.Fatalf("the link signs in %q", grant.username)
	}
	tokenID := strings.Repeat("1", 32)
	if _, err := f.m.EnsureWebsiteLogin(tokenID, siteD, "bakery.ali", "", ""); err != ErrLoginUsernameTaken {
		t.Fatalf("a token takes a person's login over: %v", err)
	}
	if _, err := f.m.EnsureWebsiteLogin(tokenID, siteD, "whmcs-42", "", ""); err != nil {
		t.Fatal(err)
	}
}

const siteD = "dddddddddddddddddddddddddddddddd"

// A customer confirms with its own passkey, and only with its own.
func TestACustomerConfirmsAPersonWithItsOwnPasskey(t *testing.T) {
	f := passkeyPanel(t)
	cookie, csrf := f.signInWithPassword(t, "admin", setupWords, f.secret)
	setUp := func(link string) (string, *http.Cookie, string) {
		token := linkToken(t, link)
		w := f.remote("POST", resetBegin, jsonBody(map[string]string{"token": token}), nil, "")
		secret := decodeBody[customerSetupSecret](t, w.Body.Bytes()).Secret
		w = f.remote("POST", resetFinish, jsonBody(map[string]string{"token": token, "password": customerPassword, "totp_code": codeAt(t, secret, f.clock.now)}), nil, "")
		if w.Code != 200 {
			t.Fatalf("set up: %d %s", w.Code, w.Body.String())
		}
		f.refill()
		return secret, w.Result().Cookies()[0], decodeBody[Session](t, w.Body.Bytes()).CSRFToken
	}
	w := f.remote("POST", "/api/v1/session/customers", jsonBody(map[string]any{"username": "bakery", "websites": []string{siteA}}), cookie, csrf)
	secret, bakery, bakeryCSRF := setUp(decodeBody[CustomerSetupLink](t, w.Body.Bytes()).SetupLink)
	mine, admins, alis := newSoftKey(t), newSoftKey(t), newSoftKey(t)
	f.addPasskey(t, mine, bakery, bakeryCSRF, customerPassword, secret, "Laptop")
	f.refill()
	f.addPasskey(t, admins, cookie, csrf, setupWords, f.secret, "Admin's")
	post := func(username, action string, k *softKey, name string) *httptest.ResponseRecorder {
		f.refill()
		var body map[string]json.RawMessage
		_ = json.Unmarshal([]byte(f.proof(t, k)), &body)
		if action == "add" {
			body["name"] = json.RawMessage(jsonBody(name))
		}
		return f.remote("POST", personPath(username, action), jsonBody(body), bakery, bakeryCSRF)
	}
	refusedWith(t, "an admin's passkey", post("bakery.ali", "add", admins, "Ali"), 422, "invalid_credentials")
	w = post("bakery.ali", "add", mine, "Ali")
	if w.Code != 200 {
		t.Fatalf("add with a passkey: %d %s", w.Code, w.Body.String())
	}
	aliSecret, ali, aliCSRF := setUp(decodeBody[PersonSetupLink](t, w.Body.Bytes()).SetupLink)
	f.addPasskey(t, alis, ali, aliCSRF, customerPassword, aliSecret, "Phone")
	if w := f.passkeySignIn(t, alis, false); w.Code != 200 || decodeBody[Session](t, w.Body.Bytes()).Username != "bakery.ali" {
		t.Fatalf("a person's passkey: %d %s", w.Code, w.Body.String())
	}
	refusedWith(t, "a person's passkey for the customer", post("bakery.eve", "add", alis, ""), 422, "invalid_credentials")
	f.remote("POST", "/api/v1/session/customers/bakery/state", `{"disabled":true}`, cookie, csrf)
	f.refill()
	if w := f.passkeySignIn(t, alis, false); w.Code == 200 {
		t.Fatal("a person of a customer that is turned off signed in with a passkey")
	}
}

// The file says what a person is, and one that does not add up is refused
// whole, as every damaged login file is.
func TestAStoredPersonMustBeACustomers(t *testing.T) {
	f := peopleFixture(t)
	f.add(t, "bakery.ali", "Ali")
	good, err := os.ReadFile(filepath.Join(f.m.dir, customersFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(good), `"of"`) != 1 {
		t.Fatal("only a person is stored with whose it is")
	}
	break_ := map[string]func(c map[string]any){
		"of nobody":          func(c map[string]any) { c["of"] = "ghost" },
		"of itself":          func(c map[string]any) { c["of"] = "bakery.ali" },
		"of another":         func(c map[string]any) { c["of"] = "cafe" },
		"named otherwise":    func(c map[string]any) { c["username"] = "ali" },
		"with websites":      func(c map[string]any) { c["websites"] = []string{siteC} },
		"made by an API key": func(c map[string]any) { c["token"] = strings.Repeat("1", 32) },
	}
	for name, change := range break_ {
		var file map[string]any
		if json.Unmarshal(good, &file) != nil {
			t.Fatal("not JSON")
		}
		for _, c := range file["customers"].([]any) {
			if record := c.(map[string]any); record["username"] == "bakery.ali" {
				change(record)
			}
		}
		dir := t.TempDir()
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, customersFile), []byte(jsonBody(file)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadCustomers(dir, adminFile{Version: 1}); err == nil {
			t.Fatalf("a person %s was read", name)
		}
	}
}

// A sign-in that was checked just before its login was reset, turned off or
// removed gets no session after it, and one saved before is not restored.
func TestASessionStartedLate(t *testing.T) {
	f := peopleFixture(t)
	ali := f.add(t, "bakery.ali", "")
	late := func(username string) int {
		r := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/session/login", nil)
		r.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		f.m.startSession(w, r, username, true, false)
		if (w.Code == 200) != (len(w.Result().Cookies()) != 0) {
			t.Fatalf("%d with cookies %v", w.Code, w.Result().Cookies())
		}
		return w.Code
	}
	if late(ali.name) != 200 {
		t.Fatal("a session of a login that signs in")
	}
	if err := f.m.saveSessions(); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(f.m.dir, savedSessionsFile))
	if err != nil {
		t.Fatal(err)
	}
	restored := func() int {
		t.Helper()
		if err := os.WriteFile(filepath.Join(f.m.dir, savedSessionsFile), saved, 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := Open(f.m.dir)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, a := range m.active {
			if a.username == ali.name {
				n++
			}
		}
		return n
	}
	if n := restored(); n != 2 {
		t.Fatalf("%d sessions restored, want 2", n)
	}
	f.asAdmin("bakery/state", `{"disabled":true}`)
	if late("bakery") != 409 || late(ali.name) != 409 || restored() != 0 {
		t.Fatal("a session of a customer that is turned off")
	}
	f.asAdmin("bakery/state", `{"disabled":false}`)
	if w := f.asAdmin("bakery.ali/setup-link", `{}`); w.Code != 200 || late(ali.name) != 409 || restored() != 0 {
		t.Fatal("a session of a login that was reset")
	}
	if w := f.asAdmin("bakery.ali/delete", `{}`); w.Code != 200 || late(ali.name) != 409 || restored() != 0 {
		t.Fatal("a session of a login that was removed")
	}
}
