package operator

import "testing"

func TestBrandOwner(t *testing.T) {
	f := resellerFixture(t) // agency is a reseller, bakery its customer, cafe the admin's
	if w := f.act(t, f.cafe, "cafe.helper", "add", "Helper"); w.Code != 200 {
		t.Fatalf("add a person: %d %s", w.Code, w.Body.String())
	}
	if w := f.act(t, f.bakery, "bakery.helper", "add", "Helper"); w.Code != 200 {
		t.Fatalf("add a person: %d %s", w.Code, w.Body.String())
	}
	if w := f.act(t, f.agency, "agency.helper", "add", "Helper"); w.Code != 200 {
		t.Fatalf("add a person: %d %s", w.Code, w.Body.String())
	}
	customers := f.m.customers.Load()
	i, _ := customers.find("agency")
	since := customers.Customers[i].CreatedAt
	for login, want := range map[string]BrandOwner{
		"":              {},
		"nobody":        {},
		"ada":           {},
		"cafe":          {Main: true},
		"cafe.helper":   {},
		"agency":        {Reseller: "agency", Since: since, Own: true, Main: true},
		"agency.helper": {Reseller: "agency", Since: since, Own: true},
		"bakery":        {Reseller: "agency", Since: since, Main: true},
		"bakery.helper": {Reseller: "agency", Since: since},
	} {
		if got := f.m.BrandOwner(login); got != want {
			t.Errorf("%q: %+v, want %+v", login, got, want)
		}
	}
	if since.IsZero() {
		t.Fatal("the reseller's login has no date")
	}
}
