package operator

import (
	"maps"
	"slices"
	"testing"
)

// Who signs in for a customer and what it has, for reading a record about it:
// its own login and its people, never another customer's, and only for the name
// of a customer.
func TestCustomerReach(t *testing.T) {
	f := peopleFixture(t)
	f.add(t, "bakery.ali", "Ali at the till")
	got, found := f.m.CustomerReach("bakery")
	if names := slices.Sorted(maps.Keys(got.Logins)); !found || !slices.Equal(names, []string{"bakery", "bakery.ali"}) || !slices.Equal(got.Websites, []string{siteA, siteB}) {
		t.Fatalf("bakery: %+v %v", got, found)
	}
	for name, made := range got.Logins {
		logins := f.m.customers.Load()
		if i, _ := logins.find(name); made.IsZero() || !made.Equal(logins.Customers[i].CreatedAt) {
			t.Fatalf("%s was made %v", name, made)
		}
	}
	// What is answered is a copy.
	got.Websites[0] = "changed"
	if again, _ := f.m.CustomerReach("bakery"); !slices.Equal(again.Websites, []string{siteA, siteB}) {
		t.Fatalf("the customer's own list was changed: %v", again.Websites)
	}
	if got, found := f.m.CustomerReach("cafe"); !found || len(got.Logins) != 1 {
		t.Fatalf("cafe: %+v %v", got, found)
	}
	for _, other := range []string{"", "bakery.ali", "Bakery", "bakery.", "nobody", "../bakery", f.admin.name} {
		if got, found := f.m.CustomerReach(other); found {
			t.Fatalf("%q: %+v", other, got)
		}
	}
	// The websites are the ones it has now.
	if err := f.m.ForgetWebsite(siteB); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.m.CustomerReach("bakery"); !slices.Equal(got.Websites, []string{siteA}) {
		t.Fatalf("after a website went: %v", got.Websites)
	}
}
