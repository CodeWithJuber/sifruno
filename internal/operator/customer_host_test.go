package operator

import "testing"

func TestCustomerHost(t *testing.T) {
	f := resellerFixture(t) // agency is a reseller, bakery its customer, cafe the admin's
	if w := f.act(t, f.bakery, "bakery.helper", "add", "Helper"); w.Code != 200 {
		t.Fatalf("add a person: %d %s", w.Code, w.Body.String())
	}
	for username, reseller := range map[string]bool{"agency": false, "cafe": false, "bakery": true} {
		customers := f.m.customers.Load()
		i, _ := customers.find(username)
		c := customers.Customers[i]
		want := CustomerHost{Username: username, Name: c.Name, Since: c.CreatedAt, Reseller: reseller}
		if reseller {
			j, _ := customers.find("agency")
			want.Under, want.UnderSince = "agency", customers.Customers[j].CreatedAt
		}
		if got, found := f.m.CustomerHost(username); !found || got != want || got.Since.IsZero() {
			t.Errorf("%s: %+v %v", username, got, found)
		}
	}
	for _, other := range []string{"", "nobody", "bakery.helper", "Cafe", f.admin.name} {
		if got, found := f.m.CustomerHost(other); found {
			t.Errorf("%q: %+v", other, got)
		}
	}
}

func TestCustomerHasWebsite(t *testing.T) {
	f := resellerFixture(t)
	customers := f.m.customers.Load()
	i, _ := customers.find("cafe")
	if len(customers.Customers[i].Websites) == 0 {
		t.Fatal("the cafe has no website")
	}
	site := customers.Customers[i].Websites[0]
	if !f.m.CustomerHasWebsite("cafe", site) {
		t.Error("the cafe does not have its own website")
	}
	for _, other := range [][2]string{{"cafe", "nothing"}, {"cafe", ""}, {"nobody", site}, {"Cafe", site}, {f.admin.name, site}} {
		if f.m.CustomerHasWebsite(other[0], other[1]) {
			t.Errorf("%q has %q", other[0], other[1])
		}
	}
}

// A reseller is the login an admin gave customers to: not its customer, not a
// person it added and not another customer.
func TestResellerLogin(t *testing.T) {
	f := resellerFixture(t)
	if w := f.act(t, f.bakery, "bakery.helper", "add", "Helper"); w.Code != 200 {
		t.Fatalf("add a person: %d %s", w.Code, w.Body.String())
	}
	customers := f.m.customers.Load()
	i, _ := customers.find("agency")
	c := customers.Customers[i]
	if got, found := f.m.ResellerLogin("agency"); !found || got != (ResellerLogin{Username: "agency", Name: c.Name, Since: c.CreatedAt, Email: c.Email, SignsIn: c.ready()}) || got.Since.IsZero() {
		t.Errorf("%+v %v", got, found)
	}
	for _, other := range []string{"", "nobody", "bakery", "bakery.helper", "cafe", "Agency", f.admin.name} {
		if got, found := f.m.ResellerLogin(other); found {
			t.Errorf("%q: %+v", other, got)
		}
	}
}
