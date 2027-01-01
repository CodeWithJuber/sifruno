package operator

import (
	"reflect"
	"testing"
)

// Whom the panel writes to about a website: the admin's own customers that
// have it, and no one else who can open it.
func TestWebsiteOwners(t *testing.T) {
	f := resellerFixture(t)
	address := func(username, email string) {
		t.Helper()
		if w := f.asAdmin(username+"/profile", jsonBody(map[string]any{"name": "The " + username, "email": email})); w.Code != 200 {
			t.Fatalf("%s: %d %s", username, w.Code, w.Body.String())
		}
	}
	want := func(what, website string, owners ...WebsiteOwner) {
		t.Helper()
		if got := f.m.WebsiteOwners(website); !reflect.DeepEqual(got, owners) {
			t.Fatalf("%s: %+v, want %+v", what, got, owners)
		}
	}
	want("nobody has an address", siteA)
	address("agency", "agency@example.test")
	address("bakery", "bakery@example.test")
	address("cafe", "cafe@example.test")
	agency := WebsiteOwner{Username: "agency", Name: "The agency", Email: "agency@example.test", SignsIn: true}
	cafe := WebsiteOwner{Username: "cafe", Name: "The cafe", Email: "cafe@example.test", SignsIn: true}
	// bakery has siteA too, and is the reseller's to write to.
	want("a reseller's customer's website", siteA, agency)
	want("a customer's", siteC, cafe)
	want("nobody's", "ffffffffffffffffffffffffffffffff")
	// A person the customer added reaches the website and is not written to.
	w := f.act(t, f.cafe, "cafe.helper", "add", "Helper")
	if w.Code != 200 {
		t.Fatalf("add a person: %d %s", w.Code, w.Body.String())
	}
	want("with a person of its own", siteC, cafe)
	// A second login of the same website that is not set up yet.
	createLogin(t, f.h, f.admin.cookie, f.admin.csrf, "waiter", siteC)
	address("waiter", "waiter@example.test")
	waiter := WebsiteOwner{Username: "waiter", Name: "The waiter", Email: "waiter@example.test"}
	want("two customers of one website", siteC, cafe, waiter)
	if w := f.asAdmin("cafe/state", `{"disabled":true}`); w.Code != 200 {
		t.Fatalf("turn off: %d %s", w.Code, w.Body.String())
	}
	want("turned off", siteC, waiter)
}
