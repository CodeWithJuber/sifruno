package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	planA = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	planB = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
	siteE = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	siteF = "ffffffffffffffffffffffffffffffff"
)

func grantBody(customers, websites int, plans ...string) string {
	return jsonBody(map[string]any{"customers": customers, "websites": websites, "plans": plans})
}

// makes lets a reseller make websites, as an admin does.
func (f *resellerRig) makes(t *testing.T, username string, websites int, plans ...string) {
	t.Helper()
	if w := f.asAdmin(username+"/reseller", grantBody(3, websites, plans...)); w.Code != 200 {
		t.Fatalf("let %s make websites: %d %s", username, w.Code, w.Body.String())
	}
}

// wants is a website the login asks for now, for one of its customers.
func (f *resellerRig) wants(t *testing.T, username, customer string) NewWebsite {
	t.Helper()
	customers := f.m.customers.Load()
	i, found := customers.find(username)
	if !found {
		t.Fatalf("no login %s", username)
	}
	return NewWebsite{Login: username, Since: customers.Customers[i].CreatedAt, Customer: customer}
}

func (f *resellerRig) websitesOf(username string) []string {
	customers := f.m.customers.Load()
	i, found := customers.find(username)
	if !found {
		return nil
	}
	return customers.Customers[i].Websites
}

func TestAnAdminLetsAResellerMakeWebsites(t *testing.T) {
	f := resellerFixture(t)
	have := []string{planA, planB}
	f.m.CheckPlansWith(func(context.Context) ([]string, error) { return have, nil })

	w := f.asAdmin("agency/reseller", grantBody(3, 20, planB, planA, planB))
	if w.Code != 200 {
		t.Fatalf("the grant: %d %s", w.Code, w.Body.String())
	}
	got := decodeBody[CustomerLogin](t, w.Body.Bytes()).Reseller
	if got == nil || got.Customers != 3 || got.Websites != 20 || !slices.Equal(got.Plans, []string{planA, planB}) {
		t.Fatalf("granted %+v", got)
	}
	// Both lists say so, and a copy of an answer changes nothing stored.
	if l := f.list(t, "/api/v1/session/customers", f.admin).named(t, "agency"); l.Reseller.Websites != 20 || len(l.Reseller.Plans) != 2 {
		t.Fatalf("listed %+v", l.Reseller)
	}
	for name, body := range map[string]string{
		"websites on no plan":       grantBody(3, 2),
		"plans without websites":    grantBody(3, 0, planA),
		"too many websites":         grantBody(3, 65, planA),
		"fewer than none":           grantBody(3, -1, planA),
		"websites and no customers": grantBody(0, 2, planA),
		"a plan by its name":        grantBody(3, 2, "Starter"),
		"a plan that is gone":       grantBody(3, 2, planA, siteF),
		"no customers named":        `{"websites":2,"plans":["` + planA + `"]}`,
	} {
		if w := f.asAdmin("agency/reseller", body); w.Code != 422 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	f.m.CheckPlansWith(func(context.Context) ([]string, error) { return nil, errors.New("no disk") })
	if w := f.asAdmin("agency/reseller", grantBody(3, 2, planA)); w.Code != 503 {
		t.Fatalf("the plans cannot be read: %d", w.Code)
	}
	if c := f.list(t, "/api/v1/session/customers", f.admin).named(t, "agency"); c.Reseller.Websites != 20 {
		t.Fatalf("a refusal changed the grant: %+v", c.Reseller)
	}

	// Fewer than it has only stops new ones, and none at all is what every
	// reseller had before: the file says nothing about websites then, so a
	// release that knows resellers and not this still reads it.
	f.m.CheckPlansWith(func(context.Context) ([]string, error) { return have, nil })
	f.makes(t, "agency", 1, planA)
	if got := f.websitesOf("agency"); len(got) != 2 {
		t.Fatalf("a lower number took websites: %v", got)
	}
	f.makes(t, "agency", 0)
	raw, err := os.ReadFile(filepath.Join(f.m.dir, customersFile))
	var stored struct {
		Customers []struct {
			Username string
			Reseller map[string]any
		}
	}
	if err != nil || json.Unmarshal(raw, &stored) != nil {
		t.Fatalf("read the file: %v", err)
	}
	for _, c := range stored.Customers {
		if _, more := c.Reseller["customers"]; c.Reseller != nil && (!more || len(c.Reseller) != 1) {
			t.Errorf("%s makes no websites and is stored as %v", c.Username, c.Reseller)
		}
	}
}

// The largest request the page can send fits.
func TestAResellerMayUseEveryPlanOfAServer(t *testing.T) {
	f := resellerFixture(t)
	var plans []string
	for i := range maxResellerPlans {
		plans = append(plans, fmt.Sprintf("%032x", i+1))
	}
	f.makes(t, "agency", maxCustomerSites, plans...)
	if w := f.asAdmin("agency/reseller", grantBody(3, 2, append(plans, planA)...)); w.Code != 422 {
		t.Fatalf("more plans than a server has: %d", w.Code)
	}
}

func TestOnlyALoginThatMakesWebsitesHasItsRoutes(t *testing.T) {
	f := resellerFixture(t)
	f.m.SetCustomerRoutes([]string{"GET /b", "GET /d"}, []string{"POST /c"})
	if w := f.act(t, f.agency, "agency.ann", "add", "Ann"); w.Code != 200 {
		t.Fatalf("add a person: %d", w.Code)
	}
	plain, more := []string{"GET /b", "GET /d"}, []string{"GET /b", "GET /d", "POST /c"}
	if got := f.session(t, f.agency).Routes; !slices.Equal(got, plain) {
		t.Fatalf("a reseller that makes none: %v", got)
	}
	f.makes(t, "agency", 2, planA)
	if got := f.session(t, f.agency).Routes; !slices.Equal(got, more) {
		t.Fatalf("a reseller that makes some: %v", got)
	}
	for _, p := range []person{f.bakery, f.cafe, f.rival} {
		if got := f.session(t, p).Routes; !slices.Equal(got, plain) {
			t.Errorf("%s: %v", p.name, got)
		}
	}
	principal := func(a activeSession) Principal {
		t.Helper()
		p, ok := f.m.principalFor(a)
		if !ok {
			t.Fatalf("no principal for %+v", a)
		}
		return p
	}
	own := principal(activeSession{customer: true, username: "agency"})
	if !own.MakesWebsites() || own.Viewing() || !slices.Equal(own.Makes.Plans, []string{planA}) || own.Since.IsZero() {
		t.Errorf("the reseller: %+v", own)
	}
	if p := principal(activeSession{username: "root", viewAs: "agency"}); !p.MakesWebsites() || !p.Viewing() {
		t.Errorf("an admin viewing it: %+v", p)
	}
	if p := principal(activeSession{viewAs: "agency"}); !p.Viewing() {
		t.Errorf("the access key viewing it: %+v", p)
	}
	if p := principal(activeSession{}); p.MakesWebsites() || p.Viewing() {
		t.Errorf("an admin: %+v", p)
	}
}

func TestAResellerIsAdmittedToOneMoreWebsite(t *testing.T) {
	f := resellerFixture(t)
	f.makes(t, "agency", 4, planA)
	asked := 0
	take := func(has, most int) error {
		asked++
		if has != 2 || most != 4 {
			t.Errorf("told %d of %d", has, most)
		}
		return nil
	}
	for _, customer := range []string{"", "bakery"} {
		if err := f.m.AdmitWebsite(f.wants(t, "agency", customer), planA, take); err != nil {
			t.Fatalf("for %q: %v", customer, err)
		}
	}
	if asked != 2 {
		t.Fatalf("take ran %d times", asked)
	}
	full := errors.New("full")
	if err := f.m.AdmitWebsite(f.wants(t, "agency", ""), planA, func(int, int) error { return full }); !errors.Is(err, full) {
		t.Fatalf("what take answers: %v", err)
	}

	never := func(int, int) error { t.Error("a refused request took a place"); return nil }
	refused := func(name string, site NewWebsite, plan string, status int, field string) {
		t.Helper()
		var refusal *WebsiteRefusal
		if err := f.m.AdmitWebsite(site, plan, never); !errors.As(err, &refusal) || refusal.Status != status || refusal.Field != field || refusal.Detail == "" {
			t.Errorf("%s: %+v (%v)", name, refusal, err)
		}
	}
	own := f.wants(t, "agency", "")
	refused("another plan", own, planB, 422, "plan")
	refused("no plan", own, "", 422, "plan")
	// Whether a login exists, and whose it is, gets one answer.
	refused("another reseller's customer", f.wants(t, "agency", "florist"), planA, 422, "customer")
	refused("a customer of nobody", f.wants(t, "agency", "cafe"), planA, 422, "customer")
	refused("itself", f.wants(t, "agency", "agency"), planA, 422, "customer")
	refused("nobody", f.wants(t, "agency", "ghost"), planA, 422, "customer")
	refused("a reseller that makes none", f.wants(t, "rival", ""), planA, 403, "")
	refused("a customer that is no reseller", f.wants(t, "cafe", ""), planA, 409, "")
	refused("a login of the same name, made later", NewWebsite{Login: "agency", Since: own.Since.Add(time.Second)}, planA, 409, "")
	refused("nobody asks", NewWebsite{}, planA, 409, "")
	if w := f.asAdmin("agency/state", `{"disabled":true}`); w.Code != 200 {
		t.Fatalf("turn it off: %d %s", w.Code, w.Body.String())
	}
	refused("a login that is off", own, planA, 409, "")
}

// However many requests come at once, no more than the number get a place:
// the count and the place are taken under one lock.
func TestRequestsAtOnceCannotPassTheNumber(t *testing.T) {
	f := resellerFixture(t)
	f.makes(t, "agency", 4, planA)
	site := f.wants(t, "agency", "")
	making := 0 // guarded by the manager's lock alone
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			_ = f.m.AdmitWebsite(site, planA, func(has, most int) error {
				if has+making >= most {
					return errors.New("full")
				}
				time.Sleep(time.Millisecond)
				making++
				return nil
			})
		})
	}
	wg.Wait()
	if making != 2 {
		t.Fatalf("%d websites were started for a reseller with 2 of 4", making)
	}
}

func TestANewWebsiteGoesToTheResellerAndItsCustomer(t *testing.T) {
	f := resellerFixture(t)
	f.makes(t, "agency", 4, planA)
	given, err := f.m.GiveWebsite(f.wants(t, "agency", "bakery"), siteE)
	if err != nil || !given.Reseller || !given.Customer || given.Why != "" {
		t.Fatalf("given %+v, %v", given, err)
	}
	given, err = f.m.GiveWebsite(f.wants(t, "agency", ""), siteF)
	if err != nil || !given.Reseller || given.Customer {
		t.Fatalf("given %+v, %v", given, err)
	}
	if got := f.websitesOf("agency"); !slices.Equal(got, []string{siteA, siteB, siteE, siteF}) {
		t.Fatalf("the reseller has %v", got)
	}
	if got := f.websitesOf("bakery"); !slices.Equal(got, []string{siteA, siteE}) {
		t.Fatalf("its customer has %v", got)
	}
	// A panel that stopped after the change asks again: nothing is twice, and
	// what is on disk is what it serves.
	if given, err = f.m.GiveWebsite(f.wants(t, "agency", "bakery"), siteE); err != nil || !given.Reseller || !given.Customer {
		t.Fatalf("asked again: %+v, %v", given, err)
	}
	stored, err := loadCustomers(f.m.dir, adminFile{Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agency", "bakery"} {
		if i, _ := stored.find(name); !slices.Equal(stored.Customers[i].Websites, f.websitesOf(name)) {
			t.Errorf("%s is stored with %v", name, stored.Customers[i].Websites)
		}
	}
	// A customer that is not the reseller's gets nothing, whoever it is; the
	// reseller still gets its website.
	const next = "99999999999999999999999999999999"
	for i, customer := range []string{"cafe", "florist", "agency", "ghost"} {
		id := fmt.Sprintf("%d%s", i, next[1:])
		before := f.websitesOf(customer)
		given, err = f.m.GiveWebsite(f.wants(t, "agency", customer), id)
		if err != nil || !given.Reseller || given.Customer || !slices.Contains(f.websitesOf("agency"), id) {
			t.Errorf("for %s: %+v, %v", customer, given, err)
		}
		if customer != "agency" && !slices.Equal(before, f.websitesOf(customer)) {
			t.Errorf("%s was given a website", customer)
		}
	}
}

func TestAWebsiteStaysWithTheAdminWhenItsResellerCannotHaveIt(t *testing.T) {
	stays := func(name string, change func(t *testing.T, f *resellerRig), says string) {
		t.Run(name, func(t *testing.T) {
			f := resellerFixture(t)
			f.makes(t, "rival", 4, planA)
			site := f.wants(t, "rival", "florist")
			change(t, f)
			before := f.m.customers.Load()
			given, err := f.m.GiveWebsite(site, siteE)
			if err != nil || given.Reseller || given.Customer || !strings.Contains(given.Why, says) {
				t.Fatalf("given %+v, %v", given, err)
			}
			if f.m.customers.Load() != before {
				t.Fatal("the customers changed")
			}
		})
	}
	ok := func(t *testing.T, f *resellerRig, path, body string) {
		t.Helper()
		if w := f.asAdmin(path, body); w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	remove := func(t *testing.T, f *resellerRig) {
		t.Helper()
		ok(t, f, "florist/delete", `{}`)
		ok(t, f, "rival/delete", `{}`)
	}
	stays("removed", remove, "was removed")
	stays("another login with its name", func(t *testing.T, f *resellerRig) {
		remove(t, f)
		f.clock.now = f.clock.now.Add(time.Minute)
		f.setUp(t, "rival", linkToken(t, createLogin(t, f.h, f.admin.cookie, f.admin.csrf, "rival", siteD).SetupLink))
		f.makes(t, "rival", 4, planA)
	}, "was removed")
	stays("turned off", func(t *testing.T, f *resellerRig) { ok(t, f, "rival/state", `{"disabled":true}`) }, "turned off")
	stays("no reseller any more", func(t *testing.T, f *resellerRig) {
		ok(t, f, "florist/delete", `{}`)
		ok(t, f, "rival/reseller", `{"customers":0}`)
	}, "no reseller")
	stays("as many websites as a login can have", func(t *testing.T, f *resellerRig) {
		many := []string{siteD}
		for i := range maxCustomerSites - 1 {
			many = append(many, fmt.Sprintf("%032x", i+1))
		}
		ok(t, f, "rival/websites", jsonBody(websitesBody(many...)))
	}, "64 websites")

	// Fewer websites allowed than when it was asked for, or none, stops only
	// new ones: this one was admitted.
	f := resellerFixture(t)
	f.makes(t, "rival", 4, planA)
	site := f.wants(t, "rival", "florist")
	f.makes(t, "rival", 0)
	if given, err := f.m.GiveWebsite(site, siteE); err != nil || !given.Reseller || !given.Customer {
		t.Fatalf("after the number was lowered: %+v, %v", given, err)
	}
}

// Nothing is on a list when the file could not be written, and the panel is
// told so, to try again.
func TestAWebsiteThatCannotBeSavedIsOnNoList(t *testing.T) {
	f := resellerFixture(t)
	f.makes(t, "agency", 4, planA)
	before := f.m.customers.Load()
	if _, err := f.m.GiveWebsite(f.wants(t, "agency", "bakery"), "not an ID"); err == nil {
		t.Fatal("a website that is none was saved")
	}
	if f.m.customers.Load() != before {
		t.Fatal("what could not be saved is served")
	}
}

// A test copy a reseller makes is of a website it has, and goes to it and to
// those of its customers who have that website.
func TestAResellersCopyGoesToWhoHasItsWebsite(t *testing.T) {
	f := resellerFixture(t)
	f.makes(t, "agency", 4, planA)
	f.adds(t, f.agency, "garage", siteB)
	copyOf := func(source string) NewWebsite {
		site := f.wants(t, "agency", "")
		site.CopyOf = source
		return site
	}
	take := func(int, int) error { return nil }
	if err := f.m.AdmitWebsite(copyOf(siteA), planA, take); err != nil {
		t.Fatalf("its own website: %v", err)
	}
	var refused *WebsiteRefusal
	for _, other := range []string{siteC, siteD, siteE} {
		if err := f.m.AdmitWebsite(copyOf(other), planA, take); !errors.As(err, &refused) || refused.Status != 404 {
			t.Errorf("a website that is not its own: %v", err)
		}
	}
	// The number holds for a copy as for any website: take is told it.
	if err := f.m.AdmitWebsite(copyOf(siteA), planA, func(has, most int) error {
		if has != 2 || most != 4 {
			t.Errorf("has %d of %d", has, most)
		}
		return errors.New("full")
	}); err == nil {
		t.Error("the number was not asked about")
	}

	given, err := f.m.GiveWebsite(copyOf(siteA), siteE)
	if err != nil || !given.Reseller || !given.Customer {
		t.Fatalf("given %+v, %v", given, err)
	}
	for name, want := range map[string][]string{"agency": {siteA, siteB, siteE}, "bakery": {siteA, siteE}, "garage": {siteB}, "cafe": {siteC}, "rival": {siteD}} {
		if got := f.websitesOf(name); !slices.Equal(got, want) {
			t.Errorf("%s has %v, want %v", name, got, want)
		}
	}

	// The website was taken from it while the copy was made.
	if w := f.asAdmin("bakery/websites", jsonBody(websitesBody(siteE))); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := f.asAdmin("agency/websites", jsonBody(websitesBody(siteB, siteE))); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	before := f.m.customers.Load()
	if given, err = f.m.GiveWebsite(copyOf(siteA), siteF); err != nil || given.Reseller || given.Customer || !strings.Contains(given.Why, "did not have the website") || f.m.customers.Load() != before {
		t.Fatalf("given %+v, %v", given, err)
	}
}

// An admin's copy goes to everybody who has the website, and to nobody else.
func TestAnAdminsCopyGoesToWhoHasItsWebsite(t *testing.T) {
	f := resellerFixture(t)
	for range 2 { // the second time changes nothing
		if why, err := f.m.GiveCopy(siteA, siteE); err != nil || why != "" {
			t.Fatalf("%q, %v", why, err)
		}
		for name, want := range map[string][]string{"agency": {siteA, siteB, siteE}, "bakery": {siteA, siteE}, "cafe": {siteC}, "rival": {siteD}, "florist": {siteD}} {
			if got := f.websitesOf(name); !slices.Equal(got, want) {
				t.Errorf("%s has %v, want %v", name, got, want)
			}
		}
	}
	// A website nobody has is a copy nobody has.
	before := f.m.customers.Load()
	if why, err := f.m.GiveCopy(siteF, siteF); err != nil || why != "" || f.m.customers.Load() != before {
		t.Fatalf("%q, %v", why, err)
	}
	// What cannot be saved is on no list.
	if _, err := f.m.GiveCopy(siteA, "not an ID"); err == nil || f.m.customers.Load() != before {
		t.Fatalf("saved: %v", err)
	}
	// A reseller whose list is full does not get it, and neither does its
	// customer: a reseller has every website its customers have.
	many := []string{siteD}
	for i := range maxCustomerSites - 1 {
		many = append(many, fmt.Sprintf("%032x", i+1))
	}
	if w := f.asAdmin("rival/websites", jsonBody(websitesBody(many...))); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	before = f.m.customers.Load()
	why, err := f.m.GiveCopy(siteD, siteF)
	if err != nil || !strings.HasPrefix(why, "Not on the list of rival, florist,") || f.m.customers.Load() != before {
		t.Fatalf("%q, %v", why, err)
	}
}
