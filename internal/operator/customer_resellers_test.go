package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const myCustomers = "/api/v1/session/my-customers"

// resellerRig is a panel with a reseller, agency, that has siteA and siteB and
// may have three customers. Its customer bakery has siteA. cafe is a customer
// like any other, with siteC, and rival is another reseller, with siteD and
// one customer, florist. Everyone is set up and signed in.
type resellerRig struct {
	*peopleRig
	agency person
	rival  person
}

func resellerFixture(t *testing.T) *resellerRig {
	t.Helper()
	m, h, clock, cookie, csrf := customerFixture(t)
	f := &resellerRig{peopleRig: &peopleRig{m: m, h: h, clock: clock, admin: person{cookie: cookie, csrf: csrf}}}
	login := func(username string, websites ...string) person {
		return f.setUp(t, username, linkToken(t, createLogin(t, h, cookie, csrf, username, websites...).SetupLink))
	}
	f.agency, f.cafe, f.rival = login("agency", siteA, siteB), login("cafe", siteC), login("rival", siteD)
	f.grant(t, "agency", 3)
	f.grant(t, "rival", 1)
	f.bakery = f.setUp(t, "bakery", linkToken(t, f.adds(t, f.agency, "bakery", siteA).SetupLink))
	f.setUp(t, "florist", linkToken(t, f.adds(t, f.rival, "florist", siteD).SetupLink))
	return f
}

func (f *resellerRig) grant(t *testing.T, username string, customers int) CustomerLogin {
	t.Helper()
	w := f.asAdmin(username+"/reseller", fmt.Sprintf(`{"customers":%d}`, customers))
	if w.Code != 200 {
		t.Fatalf("grant %s: %d %s", username, w.Code, w.Body.String())
	}
	return decodeBody[CustomerLogin](t, w.Body.Bytes())
}

// asks sends a change to the reseller's routes as p. path is "" to add a
// customer, or "username/action".
func (f *resellerRig) asks(p person, path string, body any) *httptest.ResponseRecorder {
	if path != "" {
		path = "/" + path
	}
	return opRequest(f.h, "POST", myCustomers+path, jsonBody(body), p.cookie, p.csrf)
}

func (f *resellerRig) adds(t *testing.T, p person, username string, websites ...string) CustomerSetupLink {
	t.Helper()
	w := f.asks(p, "", map[string]any{"username": username, "websites": websites})
	if w.Code != 200 {
		t.Fatalf("add %s: %d %s", username, w.Code, w.Body.String())
	}
	return decodeBody[CustomerSetupLink](t, w.Body.Bytes())
}

func (f *resellerRig) list(t *testing.T, path string, p person) CustomerLoginList {
	t.Helper()
	w := opRequest(f.h, "GET", path, "", p.cookie, "")
	if w.Code != 200 {
		t.Fatalf("list %s: %d %s", path, w.Code, w.Body.String())
	}
	return decodeBody[CustomerLoginList](t, w.Body.Bytes())
}

func (l CustomerLoginList) named(t *testing.T, username string) CustomerLogin {
	t.Helper()
	for _, c := range l.Items {
		if c.Username == username {
			return c
		}
	}
	t.Fatalf("%s is not on the list %+v", username, l.Items)
	return CustomerLogin{}
}

func usernames(l CustomerLoginList) []string {
	out := []string{}
	for _, c := range l.Items {
		out = append(out, c.Username)
	}
	return out
}

func (f *resellerRig) session(t *testing.T, p person) Session {
	t.Helper()
	return decodeBody[Session](t, opRequest(f.h, "GET", "/api/v1/session", "", p.cookie, "").Body.Bytes())
}

func websitesBody(websites ...string) map[string]any { return map[string]any{"websites": websites} }

// An admin lets a customer have customers; it adds one, changes everything
// about it that its page offers, and removes it. The customer is one like any
// other.
func TestAResellerHasCustomersOfItsOwn(t *testing.T) {
	m, h, clock, cookie, csrf := customerFixture(t)
	f := &resellerRig{peopleRig: &peopleRig{m: m, h: h, clock: clock, admin: person{cookie: cookie, csrf: csrf}}}
	agency := f.setUp(t, "agency", linkToken(t, createLogin(t, h, cookie, csrf, "agency", siteA, siteB).SetupLink))
	if s := f.session(t, agency); s.Reseller {
		t.Fatal("a customer's session says it is a reseller's")
	}
	refusedWith(t, "before the grant", opRequest(h, "GET", myCustomers, "", agency.cookie, ""), 403, "reseller_only")
	if out := f.grant(t, "agency", 2); out.Reseller == nil || out.Reseller.Customers != 2 || out.Under != "" {
		t.Fatalf("the grant answers %+v", out)
	}
	// The session that was open knows it at once, and says nothing else new.
	if s := f.session(t, agency); !s.Reseller || s.Person || s.Role != "customer" {
		t.Fatalf("the reseller's session: %+v", s)
	}
	if l := f.list(t, myCustomers, agency); len(l.Items) != 0 || l.Items == nil || l.Capacity != 2 {
		t.Fatalf("a new reseller's list: %+v", l)
	}

	w := f.asks(agency, "", map[string]any{"username": "bakery", "websites": []string{siteA}, "name": "The Bakery", "email": "owner@example.com"})
	made := decodeBody[CustomerSetupLink](t, w.Body.Bytes())
	if w.Code != 200 || made.Under != "agency" || made.Reseller != nil || made.Setup != "pending" || made.Name != "The Bakery" || !slices.Equal(made.Websites, []string{siteA}) {
		t.Fatalf("add: %d %+v", w.Code, made.CustomerLogin)
	}
	// The link is in that answer only, and no list carries a secret.
	for path, p := range map[string]person{myCustomers: agency, "/api/v1/session/customers": f.admin} {
		raw := opRequest(h, "GET", path, "", p.cookie, "").Body.String()
		for _, secret := range []string{linkToken(t, made.SetupLink), "setup_link", `"hash"`, `"token"`, `"password"`, `"totp"`} {
			if !strings.Contains(raw, `"bakery"`) || strings.Contains(raw, secret) {
				t.Fatalf("%s holds %q or not the customer", path, secret)
			}
		}
	}
	bakery := f.setUp(t, "bakery", linkToken(t, made.SetupLink))
	p, restricted, ok := scopeOf(m, bakery.cookie)
	if !restricted || !ok || p.Actor != "customer:bakery" || p.Customer != "bakery" || p.Login != "bakery" || !p.Owns(siteA) || p.Owns(siteB) {
		t.Fatalf("the customer acts as %+v", p)
	}
	if s := f.session(t, bakery); s.Reseller || s.Person {
		t.Fatalf("the customer's session: %+v", s)
	}
	if l := f.list(t, "/api/v1/session/customers", f.admin); l.named(t, "agency").Reseller == nil || l.named(t, "bakery").Under != "agency" || l.Capacity != maxCustomers {
		t.Fatalf("the admin's list: %+v", l)
	}

	// The customer adds a person of its own; the reseller reads that there is
	// one.
	ali := f.setUp(t, "bakery.ali", linkToken(t, decodeBody[PersonSetupLink](t, f.act(t, bakery, "bakery.ali", "add", "Ali").Body.Bytes()).SetupLink))
	if c := f.list(t, myCustomers, agency).named(t, "bakery"); c.Setup != "done" || len(c.People) != 1 || c.People[0].Username != "bakery.ali" {
		t.Fatalf("the reseller reads %+v", c)
	}

	var ended []string
	m.SetLoginEnded(func(login string) { ended = append(ended, login) })
	change := func(action string, body any) CustomerSetupLink {
		t.Helper()
		ended = nil
		w := f.asks(agency, "bakery/"+action, body)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
		}
		return decodeBody[CustomerSetupLink](t, w.Body.Bytes())
	}
	both := []string{"customer:bakery", "customer:bakery.ali"}
	if out := change("websites", websitesBody(siteB)); !slices.Equal(out.Websites, []string{siteB}) || !slices.Equal(ended, both) {
		t.Fatalf("websites: %+v, ended %v", out.CustomerLogin, ended)
	}
	if p, _, _ := scopeOf(m, ali.cookie); p.Owns(siteA) || !p.Owns(siteB) {
		t.Fatalf("the customer's person acts as %+v", p)
	}
	if out := change("profile", map[string]string{"name": "Bread", "email": ""}); out.Name != "Bread" || out.Email != "" || ended != nil {
		t.Fatalf("profile: %+v", out.CustomerLogin)
	}
	if out := change("state", map[string]bool{"disabled": true}); !out.Disabled || !slices.Equal(ended, both) || f.signedIn(bakery) || f.signedIn(ali) || !f.signedIn(agency) {
		t.Fatalf("off: %+v, ended %v", out.CustomerLogin, ended)
	}
	if out := change("state", map[string]bool{"disabled": false}); out.Disabled {
		t.Fatalf("on: %+v", out.CustomerLogin)
	}
	reset := change("setup-link", map[string]any{})
	if reset.Setup != "pending" || reset.Under != "agency" || !slices.Equal(ended, both[:1]) {
		t.Fatalf("reset: %+v, ended %v", reset.CustomerLogin, ended)
	}
	refillLoginBuckets(m)
	if w := customerSignIn(h, "bakery", customerPassword, f.code(t, bakery)); w.Code != 401 {
		t.Fatalf("the old password after a reset: %d", w.Code)
	}
	bakery = f.setUp(t, "bakery", linkToken(t, reset.SetupLink))

	// It is all there after a restart, and an earlier panel's file is what is
	// written while nobody is a reseller.
	again, err := Open(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.customers.Load().customersUnder("agency"); !slices.Equal(got, []string{"bakery"}) {
		t.Fatalf("after a restart: %v", got)
	}
	if change("delete", map[string]any{}); f.signedIn(bakery) || !slices.Equal(ended, both) || len(f.list(t, myCustomers, agency).Items) != 0 {
		t.Fatalf("removed: ended %v", ended)
	}
	if out := f.grant(t, "agency", 0); out.Reseller != nil || f.session(t, agency).Reseller {
		t.Fatalf("the grant ended: %+v", out)
	}
	refusedWith(t, "after the grant ended", f.asks(agency, "", map[string]any{"username": "bakery", "websites": []string{siteA}}), 403, "reseller_only")
	raw, err := os.ReadFile(filepath.Join(m.dir, customersFile))
	if err != nil || strings.Contains(string(raw), "reseller") || strings.Contains(string(raw), "under") {
		t.Fatalf("a file with no reseller names one: %v", err)
	}
}

// Every one of the reseller's routes admits its own login and no other: each is
// tried by everyone else, and a change also without the token and from another
// site.
func TestOnlyAResellersOwnLoginReachesItsCustomers(t *testing.T) {
	f := resellerFixture(t)
	w := f.act(t, f.agency, "agency.eve", "add", "")
	eve := f.setUp(t, "agency.eve", linkToken(t, decodeBody[PersonSetupLink](t, w.Body.Bytes()).SetupLink))
	if s := f.session(t, eve); s.Reseller || !s.Person {
		t.Fatalf("a reseller's person: %+v", s)
	}
	before, _ := os.ReadFile(filepath.Join(f.m.dir, customersFile))
	changes := map[string]any{
		"":                  map[string]any{"username": "mallory", "websites": []string{siteA}},
		"bakery/websites":   websitesBody(siteB),
		"bakery/profile":    map[string]string{"name": "x", "email": ""},
		"bakery/state":      map[string]bool{"disabled": true},
		"bakery/setup-link": map[string]any{},
		"bakery/delete":     map[string]any{},
	}
	for _, who := range []struct {
		what   string
		p      person
		status int
		code   string
	}{
		{"a person the reseller added", eve, 403, "main_login_only"},
		{"a customer that is no reseller", f.cafe, 403, "reseller_only"},
		{"the reseller's customer", f.bakery, 403, "reseller_only"},
		{"an admin", f.admin, 403, "customer_only"},
		{"nobody", person{}, 401, "unauthorized"},
	} {
		if w := opRequest(f.h, "GET", myCustomers, "", who.p.cookie, ""); w.Code != who.status || problemCode(t, w.Body.Bytes()) != who.code {
			t.Errorf("%s lists: %d %s", who.what, w.Code, w.Body.String())
		}
		for path, body := range changes {
			if w := f.asks(who.p, path, body); w.Code != who.status || problemCode(t, w.Body.Bytes()) != who.code {
				t.Errorf("%s: %q: %d %s", who.what, path, w.Code, w.Body.String())
			}
		}
	}
	for path, body := range changes {
		if w := f.asks(person{cookie: f.agency.cookie}, path, body); w.Code != 403 {
			t.Errorf("%q without the token: %d", path, w.Code)
		}
		target := myCustomers
		if path != "" {
			target += "/" + path
		}
		r := httptest.NewRequest("POST", "http://127.0.0.1:8080"+target, strings.NewReader(jsonBody(body)))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Origin", "https://elsewhere.example")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", f.agency.csrf)
		r.AddCookie(f.agency.cookie)
		w := httptest.NewRecorder()
		if f.h.ServeHTTP(w, r); w.Code != 403 {
			t.Errorf("%q from another site: %d", path, w.Code)
		}
	}

	// The admin's own routes stay the admin's.
	for path, body := range changes {
		if path != "" {
			path = "/" + path
		}
		if w := opRequest(f.h, "POST", "/api/v1/session/customers"+path, jsonBody(body), f.agency.cookie, f.agency.csrf); w.Code != 403 || problemCode(t, w.Body.Bytes()) != "admin_only" {
			t.Errorf("a reseller on the admin's %q: %d", path, w.Code)
		}
	}
	for _, username := range []string{"agency", "bakery"} {
		if w := opRequest(f.h, "POST", "/api/v1/session/customers/"+username+"/reseller", `{"customers":100}`, f.agency.cookie, f.agency.csrf); w.Code != 403 {
			t.Errorf("a reseller grants %s: %d", username, w.Code)
		}
	}

	// An admin viewing as the reseller reads the list and changes nothing.
	if w := opRequest(f.h, "POST", "/api/v1/session/view-as", `{"username":"agency"}`, f.admin.cookie, f.admin.csrf); w.Code != 200 || !decodeBody[Session](t, w.Body.Bytes()).Reseller {
		t.Fatalf("view as: %d %s", w.Code, w.Body.String())
	}
	if l := f.list(t, myCustomers, f.admin); !slices.Equal(usernames(l), []string{"bakery"}) || l.Capacity != 3 {
		t.Fatalf("viewing, the admin reads %+v", l)
	}
	for path, body := range changes {
		w := f.asks(f.admin, path, body)
		refusedWith(t, "viewing, the admin changes "+path, w, 403, "admin_only")
		if !strings.Contains(w.Body.String(), "Go back to your admin view") {
			t.Errorf("%q does not say what to do: %s", path, w.Body.String())
		}
	}
	opRequest(f.h, "POST", "/api/v1/session/view-as/end", `{}`, f.admin.cookie, f.admin.csrf)
	opRequest(f.h, "POST", "/api/v1/session/view-as", `{"username":"cafe"}`, f.admin.cookie, f.admin.csrf)
	refusedWith(t, "viewing a customer that is no reseller", opRequest(f.h, "GET", myCustomers, "", f.admin.cookie, ""), 403, "reseller_only")
	opRequest(f.h, "POST", "/api/v1/session/view-as/end", `{}`, f.admin.cookie, f.admin.csrf)

	if after, _ := os.ReadFile(filepath.Join(f.m.dir, customersFile)); string(after) != string(before) {
		t.Fatal("a refused request changed the customers")
	}
}

// A username that is not one of the reseller's customers gets one answer,
// whoever it is, and whether anyone has it.
func TestAResellerLearnsOfNobodyElse(t *testing.T) {
	f := resellerFixture(t)
	if w := f.act(t, f.bakery, "bakery.ali", "add", ""); w.Code != 200 {
		t.Fatalf("add a person: %d", w.Code)
	}
	f.m.adminMu.Lock()
	f.m.admins.Admins = append(f.m.admins.Admins, adminRecord{Username: "boss"})
	f.m.adminMu.Unlock()
	before, _ := os.ReadFile(filepath.Join(f.m.dir, customersFile))
	for action, body := range map[string]any{
		"websites": websitesBody(siteA), "profile": map[string]string{"name": "x", "email": ""},
		"state": map[string]bool{"disabled": true}, "setup-link": map[string]any{}, "delete": map[string]any{},
	} {
		nobody := f.asks(f.agency, "nobody/"+action, body)
		refusedWith(t, action, nobody, 404, "customer_not_found")
		for _, username := range []string{"boss", "cafe", "rival", "florist", "agency", "bakery.ali", "Not-A-Username"} {
			if w := f.asks(f.agency, username+"/"+action, body); w.Code != 404 || w.Body.String() != nobody.Body.String() {
				t.Errorf("%s of %s: %d %s", action, username, w.Code, w.Body.String())
			}
		}
	}
	// A new username that is taken is refused alike, and not said to be whose.
	add := func(username string) *httptest.ResponseRecorder {
		return f.asks(f.agency, "", map[string]any{"username": username, "websites": []string{siteA}})
	}
	taken := add("boss")
	refusedWith(t, "an admin's username", taken, 409, "username_taken")
	for _, username := range []string{"cafe", "florist", "bakery", "agency"} {
		if w := add(username); w.Code != 409 || w.Body.String() != taken.Body.String() {
			t.Errorf("add %s: %d %s", username, w.Code, w.Body.String())
		}
	}
	// A person's name is refused before that, so it does not say who has people.
	if person, nobody := add("bakery.ali"), add("bakery.nobody"); person.Code != 422 || person.Body.String() != nobody.Body.String() {
		t.Errorf("a person's username: %d %s", person.Code, person.Body.String())
	}
	// So is a website that is not its own: one of another customer, one of no
	// customer, and one that is not on this server.
	f.m.CheckWebsitesWith(func(_ context.Context, ids []string) ([]string, error) {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id != unknownSite }), nil
	})
	notMine := f.asks(f.agency, "bakery/websites", websitesBody(siteA, siteC))
	refusedWith(t, "another customer's website", notMine, 422, "unknown_website")
	for _, w := range []*httptest.ResponseRecorder{
		f.asks(f.agency, "bakery/websites", websitesBody(siteA, unknownSite)),
		f.asks(f.agency, "bakery/websites", websitesBody(siteA, strings.Repeat("e", 32))),
		f.asks(f.agency, "", map[string]any{"username": "newcomer", "websites": []string{siteD}}),
		f.asks(f.agency, "", map[string]any{"username": "newcomer", "websites": []string{unknownSite, siteA}}),
	} {
		if w.Code != 422 || w.Body.String() != notMine.Body.String() {
			t.Errorf("a website that is not the reseller's: %d %s", w.Code, w.Body.String())
		}
	}
	if after, _ := os.ReadFile(filepath.Join(f.m.dir, customersFile)); string(after) != string(before) {
		t.Fatal("a refused request changed the customers")
	}
	if l := f.list(t, myCustomers, f.agency); !slices.Equal(usernames(l), []string{"bakery"}) {
		t.Fatalf("the reseller reads %v", usernames(l))
	}
	if l := f.list(t, myCustomers, f.rival); !slices.Equal(usernames(l), []string{"florist"}) {
		t.Fatalf("the other reseller reads %v", usernames(l))
	}
}

const unknownSite = "0123456789abcdef0123456789abcdef"

// What an admin can no longer do to a reseller while it has customers, and
// what it is told.
func TestAResellerKeepsWhatItsCustomersHave(t *testing.T) {
	f := resellerFixture(t)
	says := func(what string, w *httptest.ResponseRecorder, code string, words ...string) {
		t.Helper()
		refusedWith(t, what, w, 409, code)
		for _, word := range words {
			if !strings.Contains(w.Body.String(), word) {
				t.Errorf("%s: %s does not say %q", what, w.Body.String(), word)
			}
		}
	}
	says("the website bakery has", f.asAdmin("agency/websites", jsonBody(websitesBody(siteB))), "website_with_customer", "customer bakery,", "Take it from bakery first, or remove that login if it is its only website, then from agency.")
	f.adds(t, f.agency, "deli", siteA, siteB)
	says("a website two have", f.asAdmin("agency/websites", jsonBody(websitesBody(siteB))), "website_with_customer", "bakery and 1 more", "Take it from them first, or remove a login that has no other website, then from agency.")
	says("no reseller", f.asAdmin("agency/reseller", `{"customers":0}`), "reseller_has_customers", "2 customers", "Remove those logins first")
	says("fewer than it has", f.asAdmin("agency/reseller", `{"customers":1}`), "reseller_has_customers", "2 customers", "at least 2")
	says("remove it", f.asAdmin("agency/delete", `{}`), "reseller_has_customers", "2 customers", "Remove those logins first")
	if out := f.grant(t, "agency", 2); out.Reseller.Customers != 2 {
		t.Fatalf("as many as it has: %+v", out)
	}
	if l := f.list(t, "/api/v1/session/customers", f.admin); !slices.Equal(l.named(t, "agency").Websites, []string{siteA, siteB}) {
		t.Fatalf("a refused change took a website: %+v", l.named(t, "agency"))
	}

	// An admin changes a reseller's customer within the reseller's websites.
	if w := f.asAdmin("bakery/websites", jsonBody(websitesBody(siteA, siteB))); w.Code != 200 {
		t.Fatalf("within: %d %s", w.Code, w.Body.String())
	}
	says("a website the reseller does not have", f.asAdmin("bakery/websites", jsonBody(websitesBody(siteA, siteC))), "not_resellers_website", "reseller agency", "Give that website to agency first, then to bakery")

	// Nobody is both, and a person is neither.
	says("a reseller's customer", f.asAdmin("bakery/reseller", `{"customers":1}`), "resellers_customer", "reseller agency")
	if w := f.act(t, f.bakery, "bakery.ali", "add", ""); w.Code != 200 {
		t.Fatalf("add a person: %d", w.Code)
	}
	says("a person", f.asAdmin("bakery.ali/reseller", `{"customers":1}`), "customers_person")
	for _, body := range []string{`{}`, `{"customers":-1}`, `{"customers":101}`} {
		refusedWith(t, body, f.asAdmin("cafe/reseller", body), 422, "invalid_request")
	}
	if w := f.asAdmin("nobody/reseller", `{"customers":1}`); w.Code != 404 {
		t.Fatalf("a grant to nobody: %d", w.Code)
	}
	f.grant(t, "cafe", 100)

	// The number is what the admin chose, and the host raises it.
	w := f.asks(f.agency, "", map[string]any{"username": "third", "websites": []string{siteA}})
	says("more than it may have", w, "reseller_limit", "Ask your host for more")
	f.grant(t, "agency", 3)
	f.adds(t, f.agency, "third", siteA)

	// The customers go one by one, and then so does the reseller.
	for _, username := range []string{"bakery", "deli", "third"} {
		if w := f.asAdmin(username+"/delete", `{}`); w.Code != 200 {
			t.Fatalf("remove %s: %d %s", username, w.Code, w.Body.String())
		}
	}
	if w := f.asAdmin("agency/delete", `{}`); w.Code != 200 {
		t.Fatalf("remove the reseller: %d %s", w.Code, w.Body.String())
	}
}

// A reseller's customers count among the logins this server keeps.
func TestAResellersCustomersCountForTheServer(t *testing.T) {
	f := resellerFixture(t)
	f.m.adminMu.Lock()
	next := f.m.customers.Load().clone()
	for i := len(next.Customers); i < maxCustomers-1; i++ {
		next.Customers = append(next.Customers, customerRecord{Username: fmt.Sprintf("filler-%d", i), Websites: []string{siteC}, Setup: &setupLink{Hash: strings.Repeat("A", 43), ExpiresAt: time.Now()}, CreatedAt: time.Now()})
	}
	f.m.customers.Store(&next)
	f.m.adminMu.Unlock()
	f.adds(t, f.agency, "last", siteA)
	w := f.asks(f.agency, "", map[string]any{"username": "over", "websites": []string{siteA}})
	refusedWith(t, "one more than the server keeps", w, 409, "customer_limit")
	if !strings.Contains(w.Body.String(), "Ask your host") {
		t.Fatalf("not said what to do: %s", w.Body.String())
	}
	refusedWith(t, "an admin's", opRequest(f.h, "POST", "/api/v1/session/customers", jsonBody(map[string]any{"username": "over", "websites": []string{siteA}}), f.admin.cookie, f.admin.csrf), 409, "customer_limit")
}

// A website that is gone leaves the reseller and its customers together,
// whether the panel deleted it or a page saves the list it had.
func TestAGoneWebsiteLeavesTheResellerAndItsCustomers(t *testing.T) {
	f := resellerFixture(t)
	f.adds(t, f.agency, "deli", siteA, siteB)
	gone := map[string]bool{siteA: true}
	f.m.CheckWebsitesWith(func(_ context.Context, ids []string) ([]string, error) {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !gone[id] }), nil
	})
	refusedWith(t, "a gone website for a new customer", f.asks(f.agency, "", map[string]any{"username": "third", "websites": []string{siteA, siteB}}), 422, "unknown_website")
	var ended []string
	f.m.SetLoginEnded(func(login string) { ended = append(ended, login) })
	if w := f.asAdmin("agency/websites", jsonBody(websitesBody(siteA, siteB))); w.Code != 200 {
		t.Fatalf("save the list with a gone website: %d %s", w.Code, w.Body.String())
	}
	if !slices.Equal(ended, []string{"customer:agency", "customer:bakery", "customer:deli"}) {
		t.Fatalf("ended %v", ended)
	}
	have := func(want map[string][]string) {
		t.Helper()
		l := f.list(t, "/api/v1/session/customers", f.admin)
		for username, websites := range want {
			if got := l.named(t, username).Websites; !slices.Equal(got, websites) {
				t.Fatalf("%s has %v, want %v", username, got, websites)
			}
		}
	}
	have(map[string][]string{"agency": {siteB}, "bakery": {}, "deli": {siteB}, "cafe": {siteC}})
	if err := f.m.ForgetWebsite(siteB); err != nil {
		t.Fatal(err)
	}
	have(map[string][]string{"agency": {}, "bakery": {}, "deli": {}})
	if _, err := Open(f.m.dir); err != nil {
		t.Fatalf("the file is not one the panel reads: %v", err)
	}
}

// After a server is lost, every website of a reseller and its customers is
// gone. The page sends the gone ones along with the new one, so that they leave
// both lists; without them the reseller could get no website while no page
// shows what its customer still has.
func TestALostServersResellerGetsWebsitesAgain(t *testing.T) {
	f := resellerFixture(t)
	f.m.CheckWebsitesWith(func(_ context.Context, ids []string) ([]string, error) {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == unknownSite }), nil
	})
	refusedWith(t, "without the gone ones", f.asAdmin("agency/websites", jsonBody(websitesBody(unknownSite))), 409, "website_with_customer")
	refusedWith(t, "its customer first", f.asAdmin("bakery/websites", jsonBody(websitesBody(unknownSite, siteA))), 409, "not_resellers_website")
	gives := func(username string, sent ...string) {
		t.Helper()
		w := f.asAdmin(username+"/websites", jsonBody(websitesBody(sent...)))
		if w.Code != 200 || !slices.Equal(decodeBody[CustomerLogin](t, w.Body.Bytes()).Websites, []string{unknownSite}) {
			t.Fatalf("%s: %d %s", username, w.Code, w.Body.String())
		}
	}
	gives("agency", unknownSite, siteA, siteB)
	if got := f.list(t, "/api/v1/session/customers", f.admin).named(t, "bakery").Websites; len(got) != 0 {
		t.Fatalf("its customer still has %v", got)
	}
	gives("bakery", unknownSite)
}

// Turning a reseller's sign-in off, or resetting it, stops it and its people
// and leaves its customers as they are.
func TestAResellerTurnedOffLeavesItsCustomers(t *testing.T) {
	f := resellerFixture(t)
	w := f.act(t, f.agency, "agency.eve", "add", "")
	eve := f.setUp(t, "agency.eve", linkToken(t, decodeBody[PersonSetupLink](t, w.Body.Bytes()).SetupLink))
	if w := f.asAdmin("agency/state", `{"disabled":true}`); w.Code != 200 {
		t.Fatalf("off: %d", w.Code)
	}
	if f.signedIn(f.agency) || f.signedIn(eve) || !f.signedIn(f.bakery) {
		t.Fatal("off must end the reseller's and its people's sessions, and not its customer's")
	}
	refillLoginBuckets(f.m)
	if w := customerSignIn(f.h, "bakery", customerPassword, f.code(t, f.bakery)); w.Code != 200 {
		t.Fatalf("its customer signs in: %d", w.Code)
	}
	if w := customerSignIn(f.h, "agency", customerPassword, f.code(t, f.agency)); w.Code != 401 {
		t.Fatalf("the reseller signs in while off: %d", w.Code)
	}
	if w := f.asAdmin("agency/state", `{"disabled":false}`); w.Code != 200 {
		t.Fatalf("on: %d", w.Code)
	}
	w = f.asAdmin("agency/setup-link", `{}`)
	reset := decodeBody[CustomerSetupLink](t, w.Body.Bytes())
	if w.Code != 200 || reset.Reseller == nil || reset.Reseller.Customers != 3 || !f.signedIn(f.bakery) {
		t.Fatalf("reset: %d %+v", w.Code, reset.CustomerLogin)
	}
	agency := f.setUp(t, "agency", linkToken(t, reset.SetupLink))
	if l := f.list(t, myCustomers, agency); !slices.Equal(usernames(l), []string{"bakery"}) {
		t.Fatalf("after its reset the reseller reads %v", usernames(l))
	}
}

// meanwhile is a request body: before it is read, and so after the request was
// admitted, something else happens.
type meanwhile struct {
	io.Reader
	do func()
}

func (b *meanwhile) Read(p []byte) (int, error) {
	if b.do != nil {
		do := b.do
		b.do = nil
		do()
	}
	return b.Reader.Read(p)
}

// A reseller that stops being one while its request is under way changes
// nothing: the change looks at the login again when it is made.
func TestAResellerIsLookedAtAgainWhenTheChangeIsMade(t *testing.T) {
	for name, stop := range map[string]func(t *testing.T, f *resellerRig){
		"no reseller any more": func(t *testing.T, f *resellerRig) {
			if w := f.asAdmin("bakery/delete", `{}`); w.Code != 200 {
				t.Fatalf("remove its customer: %d", w.Code)
			}
			f.grant(t, "agency", 0)
		},
		"turned off": func(t *testing.T, f *resellerRig) {
			if w := f.asAdmin("agency/state", `{"disabled":true}`); w.Code != 200 {
				t.Fatalf("off: %d", w.Code)
			}
		},
	} {
		f := resellerFixture(t)
		r := httptest.NewRequest("POST", "http://127.0.0.1:8080"+myCustomers, nil)
		r.Body = io.NopCloser(&meanwhile{Reader: strings.NewReader(jsonBody(map[string]any{"username": "late", "websites": []string{siteA}})), do: func() { stop(t, f) }})
		r.ContentLength = -1
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Origin", "http://127.0.0.1:8080")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", f.agency.csrf)
		r.AddCookie(f.agency.cookie)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, r)
		refusedWith(t, name, w, 409, "login_changed")
		if _, found := f.m.customers.Load().find("late"); found {
			t.Fatalf("%s: the customer was made", name)
		}
	}
}

// opens is the login that the token's sign-in link for the website signs in, ""
// for an admin's link. It uses the link up without a session, because a fifth
// session of a customer ends its first.
func (f *resellerRig) opens(t *testing.T, site, token string) string {
	t.Helper()
	link, err := f.m.MintSignInLink(site, token)
	if err != nil || link.Setup {
		t.Fatalf("a sign-in link for token %q: setup %t, %v", token, link.Setup, err)
	}
	_, secret, _ := strings.Cut(link.URL, "#")
	grant, ok := f.m.takeSignInLink(secret)
	if !ok {
		t.Fatalf("the link for token %q does not work", token)
	}
	return grant.username
}

// An admin's link for a website of the reseller's customer opens that customer
// and not the reseller, whatever state the customer is in. An API token's opens
// the reseller, its billing system's client, and never the customer.
func TestASignInLinkOpensTheResellersCustomer(t *testing.T) {
	f := resellerFixture(t)
	f.m.SetPublicAddress("https://panel.example.test")
	if got := f.opens(t, siteA, ""); got != "bakery" {
		t.Fatalf("the link for bakery's website opens %s", got)
	}
	if got := f.opens(t, siteB, ""); got != "agency" {
		t.Fatalf("the link for a website only the reseller has opens %s", got)
	}
	client := func(when string) {
		t.Helper()
		if got := f.opens(t, siteA, billingToken); got != "agency" {
			t.Fatalf("%s: a token's link opens %s", when, got)
		}
	}
	client("both sign in")
	w := finishSignIn(f.h, mintSignInToken(t, f.m, siteA))
	if w.Code != 200 || decodeBody[Session](t, w.Body.Bytes()).Username != "bakery" {
		t.Fatalf("sign in with the link: %d %s", w.Code, w.Body.String())
	}
	// Two customers of the reseller have it: nobody can tell whose it is.
	f.adds(t, f.agency, "deli", siteA)
	deli := f.asks(f.agency, "deli/setup-link", map[string]any{})
	f.setUp(t, "deli", linkToken(t, decodeBody[CustomerSetupLink](t, deli.Body.Bytes()).SetupLink))
	if _, err := f.m.MintSignInLink(siteA, ""); !errors.Is(err, ErrSeveralCustomerLogins) {
		t.Fatalf("two customers have the website: %v", err)
	}
	client("two customers have the website")
	if w := f.asks(f.agency, "deli/delete", map[string]any{}); w.Code != 200 {
		t.Fatalf("remove deli: %d", w.Code)
	}
	// Turned off, or not set up: no link, and never the reseller's session.
	if w := f.asks(f.agency, "bakery/state", map[string]bool{"disabled": true}); w.Code != 200 {
		t.Fatalf("off: %d", w.Code)
	}
	if _, err := f.m.MintSignInLink(siteA, ""); !errors.Is(err, ErrNoCustomerLogin) {
		t.Fatalf("while the customer is off: %v", err)
	}
	client("the customer is off")
	if w := f.asks(f.agency, "bakery/state", map[string]bool{"disabled": false}); w.Code != 200 {
		t.Fatalf("on: %d", w.Code)
	}
	bakery := f.asks(f.agency, "bakery/setup-link", map[string]any{})
	if bakery.Code != 200 {
		t.Fatalf("reset: %d", bakery.Code)
	}
	if _, err := f.m.MintSignInLink(siteA, ""); !errors.Is(err, ErrNoCustomerLogin) {
		t.Fatalf("while the customer has no password: %v", err)
	}
	client("the customer has no password")
	// The reseller off: no link, and never its customer's session.
	f.setUp(t, "bakery", linkToken(t, decodeBody[CustomerSetupLink](t, bakery.Body.Bytes()).SetupLink))
	if w := f.asAdmin("agency/state", `{"disabled":true}`); w.Code != 200 {
		t.Fatalf("the reseller off: %d", w.Code)
	}
	if _, err := f.m.MintSignInLink(siteA, billingToken); !errors.Is(err, ErrNoCustomerLogin) {
		t.Fatalf("a token's link while the reseller is off: %v", err)
	}
	if got := f.opens(t, siteA, ""); got != "bakery" {
		t.Fatalf("an admin's link while the reseller is off opens %s", got)
	}
}

// A billing system's login that is a reseller, and a login that belongs to
// one (POST /websites/sites/{account_id}/customer-login).
func TestABillingSystemAndAReseller(t *testing.T) {
	f := resellerFixture(t)
	f.m.SetPublicAddress("https://panel.example.test")
	ensure := func(token, site, username string) (CustomerLogin, error) {
		return f.m.EnsureWebsiteLogin(token, site, username, "", "")
	}
	stored := func() string {
		raw, _ := os.ReadFile(filepath.Join(f.m.dir, customersFile))
		return string(raw)
	}
	before := stored()
	// A login under a reseller takes no website from a token, not even in name.
	for _, site := range []string{siteA, siteB, unknownSite} {
		if _, err := ensure(billingToken, site, "bakery"); !errors.Is(err, ErrLoginUnderReseller) {
			t.Fatalf("website %s for a reseller's customer: %v", site, err)
		}
	}
	if stored() != before {
		t.Fatal("a refused call changed the customers")
	}

	// The billing system's client is a reseller: its login takes more websites
	// as before, whichever of the two logins is first on the list.
	if _, err := ensure(billingToken, unknownSite, "whmcs-7"); err != nil {
		t.Fatal(err)
	}
	link, err := f.m.MintSignInLink(unknownSite, billingToken)
	if err != nil || !link.Setup {
		t.Fatalf("the client's setup link: %+v %v", link.Setup, err)
	}
	client := f.setUp(t, "whmcs-7", linkToken(t, link.URL))
	f.grant(t, "whmcs-7", 5)
	f.setUp(t, "shop", linkToken(t, f.adds(t, client, "shop", unknownSite).SetupLink))
	turn := func() {
		f.m.adminMu.Lock()
		defer f.m.adminMu.Unlock()
		next := f.m.customers.Load().clone()
		slices.Reverse(next.Customers)
		f.m.customers.Store(&next)
	}
	for range 2 {
		if login, err := ensure(billingToken, unknownSite, "whmcs-7"); err != nil || login.Username != "whmcs-7" {
			t.Fatalf("a website the client has: %+v %v", login, err)
		}
		// Its customer has the website, so it does not move to another client.
		if _, err := ensure(billingToken, unknownSite, "whmcs-8"); !errors.Is(err, ErrWebsiteOtherLogin) {
			t.Fatalf("the website moved from under the reseller's customer: %v", err)
		}
		// The client area signs the client in, and nobody else's link does.
		for token, want := range map[string]string{billingToken: "whmcs-7", otherToken: "whmcs-7", "": "shop"} {
			if got := f.opens(t, unknownSite, token); got != want {
				t.Fatalf("a link for token %q opens %s, want %s", token, got, want)
			}
		}
		turn()
	}
	second := strings.Repeat("e", 32)
	if login, err := ensure(billingToken, second, "whmcs-7"); err != nil || len(login.Websites) != 2 {
		t.Fatalf("one more website for the reseller: %+v %v", login, err)
	}
	// One that none of its customers has still moves.
	if _, err := ensure(billingToken, second, "whmcs-8"); err != nil {
		t.Fatalf("a website only the reseller has: %v", err)
	}
	if got := f.list(t, "/api/v1/session/customers", f.admin).named(t, "whmcs-7").Websites; !slices.Equal(got, []string{unknownSite}) {
		t.Fatalf("the reseller has %v", got)
	}

	// An admin resets the client, so its login names no token any more. Until
	// it has set itself up nobody is signed in, least of all its customer.
	w := f.asAdmin("whmcs-7/setup-link", `{}`)
	if i, _ := f.m.customers.Load().find("whmcs-7"); w.Code != 200 || f.m.customers.Load().Customers[i].Token != "" {
		t.Fatalf("reset the client: %d", w.Code)
	}
	for _, token := range []string{billingToken, otherToken} {
		if link, err := f.m.MintSignInLink(unknownSite, token); !errors.Is(err, ErrNoCustomerLogin) {
			t.Fatalf("a link while the client is reset: setup %t, %v", link.Setup, err)
		}
	}
	f.setUp(t, "whmcs-7", linkToken(t, decodeBody[CustomerSetupLink](t, w.Body.Bytes()).SetupLink))
	for token, want := range map[string]string{billingToken: "whmcs-7", otherToken: "whmcs-7", "": "shop"} {
		if got := f.opens(t, unknownSite, token); got != want {
			t.Fatalf("after the reset a link for token %q opens %s, want %s", token, got, want)
		}
	}
}

// A reseller gives no customer a name that reads as another customer's person,
// or one that the billing system gives a client. An admin and a token do.
func TestAResellerChoosesNoUsernameThatIsKept(t *testing.T) {
	f := resellerFixture(t)
	for username, says := range map[string]string{"cafe.eve": "without a dot", "bakery.ali": "without a dot", "whmcs-9": "billing system"} {
		w := f.asks(f.agency, "", map[string]any{"username": username, "websites": []string{siteA}})
		refusedWith(t, username, w, 422, "invalid_username")
		if !strings.Contains(w.Body.String(), says) || !strings.Contains(w.Body.String(), "Choose ") {
			t.Errorf("%s: %s", username, w.Body.String())
		}
		if _, found := f.m.customers.Load().find(username); found {
			t.Errorf("%s was made", username)
		}
	}
	f.adds(t, f.agency, "whmcs", siteA)
	f.adds(t, f.agency, "cafe-eve_2", siteA)
	createLogin(t, f.h, f.admin.cookie, f.admin.csrf, "cafe.eve", siteC)
	createLogin(t, f.h, f.admin.cookie, f.admin.csrf, "whmcs-8", siteC)
	if _, err := f.m.EnsureWebsiteLogin(billingToken, unknownSite, "whmcs-9", "", ""); err != nil {
		t.Fatalf("the billing client's first sign-in: %v", err)
	}
}

// customers.json is read only as the panel would have written it.
func TestAStoredResellerMustBeWhole(t *testing.T) {
	f := resellerFixture(t)
	if w := f.act(t, f.bakery, "bakery.ali", "add", ""); w.Code != 200 {
		t.Fatalf("add a person: %d", w.Code)
	}
	good, err := os.ReadFile(filepath.Join(f.m.dir, customersFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(good), `"reseller"`) != 2 || strings.Count(string(good), `"under"`) != 2 {
		t.Fatalf("two resellers and their two customers are stored as such, and nobody else")
	}
	read := func(change func(logins map[string]map[string]any)) error {
		var file map[string]any
		if json.Unmarshal(good, &file) != nil {
			t.Fatal("not JSON")
		}
		logins := map[string]map[string]any{}
		for _, c := range file["customers"].([]any) {
			record := c.(map[string]any)
			logins[record["username"].(string)] = record
		}
		change(logins)
		dir := t.TempDir()
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, customersFile), []byte(jsonBody(file)), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := loadCustomers(dir, adminFile{Version: 1})
		return err
	}
	if err := read(func(map[string]map[string]any) {}); err != nil {
		t.Fatalf("the file as it is: %v", err)
	}
	grant := map[string]any{"customers": 5}
	if err := read(func(l map[string]map[string]any) {
		l["cafe"]["reseller"] = map[string]any{"customers": 5, "websites": 2, "plans": []string{planA, planB}}
	}); err != nil {
		t.Fatalf("a reseller that makes websites: %v", err)
	}
	for name, change := range map[string]func(logins map[string]map[string]any){
		"a person who is a reseller": func(l map[string]map[string]any) { l["bakery.ali"]["reseller"] = grant },
		"a person under a reseller":  func(l map[string]map[string]any) { l["bakery.ali"]["under"] = "agency" },
		"a reseller under a reseller": func(l map[string]map[string]any) {
			l["cafe"]["reseller"], l["cafe"]["under"], l["cafe"]["websites"] = grant, "agency", []string{siteA}
		},
		"under nobody": func(l map[string]map[string]any) { l["bakery"]["under"] = "ghost" },
		"under a customer that is no reseller": func(l map[string]map[string]any) {
			l["bakery"]["under"], l["cafe"]["websites"] = "cafe", []string{siteA}
		},
		"under itself": func(l map[string]map[string]any) { l["bakery"]["under"] = "bakery" },
		"under a person": func(l map[string]map[string]any) {
			l["bakery"]["under"], l["bakery"]["websites"] = "bakery.ali", []string{}
		},
		"with a website of its own":          func(l map[string]map[string]any) { l["bakery"]["websites"] = []string{siteA, siteC} },
		"with a website the reseller lost":   func(l map[string]map[string]any) { l["agency"]["websites"] = []string{siteB} },
		"whose reseller is none any more":    func(l map[string]map[string]any) { delete(l["agency"], "reseller") },
		"of a reseller of none":              func(l map[string]map[string]any) { l["cafe"]["reseller"] = map[string]any{} },
		"of a reseller of too many":          func(l map[string]map[string]any) { l["cafe"]["reseller"] = map[string]any{"customers": 101} },
		"of a reseller of a negative number": func(l map[string]map[string]any) { l["cafe"]["reseller"] = map[string]any{"customers": -1} },
		"websites on no plan": func(l map[string]map[string]any) {
			l["cafe"]["reseller"] = map[string]any{"customers": 5, "websites": 2}
		},
		"plans for no websites": func(l map[string]map[string]any) {
			l["cafe"]["reseller"] = map[string]any{"customers": 5, "plans": []string{planA}}
		},
		"more websites than a login can have": func(l map[string]map[string]any) {
			l["cafe"]["reseller"] = map[string]any{"customers": 5, "websites": 65, "plans": []string{planA}}
		},
		"a negative number of websites": func(l map[string]map[string]any) {
			l["cafe"]["reseller"] = map[string]any{"customers": 5, "websites": -1, "plans": []string{planA}}
		},
		"a plan by its name": func(l map[string]map[string]any) {
			l["cafe"]["reseller"] = map[string]any{"customers": 5, "websites": 2, "plans": []string{"Starter"}}
		},
		"a plan twice": func(l map[string]map[string]any) {
			l["cafe"]["reseller"] = map[string]any{"customers": 5, "websites": 2, "plans": []string{planA, planA}}
		},
		"websites for a login that is no reseller": func(l map[string]map[string]any) { l["cafe"]["websites_most"] = 2 },
		"more than the reseller may have": func(l map[string]map[string]any) {
			l["cafe"]["under"], l["cafe"]["websites"] = "rival", []string{siteD}
		},
	} {
		if read(change) == nil {
			t.Errorf("read: %s", name)
		}
	}
}

// The gate decides who asks; a request that passed none is given nobody's
// customers.
func TestNobodyAsksForNoCustomers(t *testing.T) {
	f := resellerFixture(t)
	for _, c := range f.m.customers.Load().Customers {
		if (customerAsker{}).has(c) {
			t.Errorf("nobody has %s", c.Username)
		}
	}
	f.m.adminMu.Lock()
	defer f.m.adminMu.Unlock()
	if _, ok := f.m.customersLocked(httptest.NewRecorder(), customerAsker{}); ok {
		t.Error("nobody may change the customers")
	}
}
