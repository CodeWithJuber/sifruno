package operator

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	billingToken = "0123456789abcdef0123456789abcdef"
	otherToken   = "fedcba9876543210fedcba9876543210"
)

func TestWebsiteLoginIsMadeOnceAndTakesMoreWebsites(t *testing.T) {
	m, _, clock, _, _ := signInPanel(t)
	login, err := m.EnsureWebsiteLogin(billingToken, siteB, "whmcs-7", " Alice Baker ", "alice@example.com")
	if err != nil || login.Username != "whmcs-7" || login.Name != "Alice Baker" || login.Email != "alice@example.com" || login.Setup != "pending" || !slices.Equal(login.Websites, []string{siteB}) {
		t.Fatalf("make: %+v %v", login, err)
	}
	// Repeated, as WHMCS does on every click: nothing changes, not even
	// the name, and no second login appears.
	clock.now = clock.now.Add(time.Hour)
	if again, err := m.EnsureWebsiteLogin(billingToken, siteB, "whmcs-7", "Someone Else", ""); err != nil || again.Name != "Alice Baker" || !slices.Equal(again.Websites, []string{siteB}) {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	// The client's second service joins the same login, in order.
	if more, err := m.EnsureWebsiteLogin(billingToken, siteA, "whmcs-7", "", ""); err != nil || !slices.Equal(more.Websites, []string{siteA, siteB}) {
		t.Fatalf("second website: %+v %v", more, err)
	}
	if n := len(m.customers.Load().Customers); n != 1 {
		t.Fatalf("%d logins", n)
	}
	// The token that made it is kept on disk and read back.
	file, err := loadCustomers(m.dir, m.admins)
	if err != nil || len(file.Customers) != 1 || file.Customers[0].Token != billingToken {
		t.Fatalf("reload: %+v %v", file, err)
	}
}

func TestWebsiteLoginRefusesWhatItDoesNotOwn(t *testing.T) {
	m, h, _, adminCookie, csrf := signInPanel(t)
	createLogin(t, h, adminCookie, csrf, "bob", siteA)
	if _, err := m.EnsureWebsiteLogin(billingToken, siteB, "whmcs-1", "", ""); err != nil {
		t.Fatal(err)
	}
	m.adminMu.Lock()
	m.admins.Admins = append(m.admins.Admins, adminRecord{Username: "boss"})
	m.adminMu.Unlock()
	admin := "boss"
	for _, c := range []struct {
		what, token, site, username, email string
		want                               error
	}{
		{"a login an admin made", billingToken, "cccccccccccccccccccccccccccccccc", "bob", "", ErrLoginUsernameTaken},
		{"an admin's username", billingToken, "cccccccccccccccccccccccccccccccc", admin, "", ErrLoginUsernameTaken},
		{"another token's login", otherToken, "cccccccccccccccccccccccccccccccc", "whmcs-1", "", ErrLoginOtherToken},
		{"a website another login has", billingToken, siteA, "whmcs-1", "", ErrWebsiteOtherLogin},
		{"a website another login has, for a new login", otherToken, siteB, "whmcs-2", "", ErrWebsiteOtherLogin},
		{"a username the panel refuses", billingToken, "cccccccccccccccccccccccccccccccc", "Whmcs 1", "", ErrLoginUsernameInvalid},
		{"an email the panel refuses", billingToken, "cccccccccccccccccccccccccccccccc", "whmcs-3", "two@at@example.com", ErrLoginProfileInvalid},
	} {
		if _, err := m.EnsureWebsiteLogin(c.token, c.site, c.username, "", c.email); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.what, err, c.want)
		}
	}
	if _, err := m.EnsureWebsiteLogin("", siteB, "whmcs-1", "", ""); err == nil {
		t.Error("made a login without a token")
	}
	customers := m.customers.Load()
	if i, _ := customers.find("bob"); !slices.Equal(customers.Customers[i].Websites, []string{siteA}) {
		t.Fatalf("bob changed: %v", customers.Customers[i].Websites)
	}
	if len(customers.Customers) != 2 {
		t.Fatalf("%d logins", len(customers.Customers))
	}
}

// WHMCS moved the service to another client: the website leaves the old
// client's login, which the same token made, for the new one.
func TestWebsiteLoginMovesAWebsiteBetweenItsOwnLogins(t *testing.T) {
	m, _, _, _, _ := signInPanel(t)
	for _, site := range []string{siteA, siteB} {
		if _, err := m.EnsureWebsiteLogin(billingToken, site, "whmcs-1", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	// The old client added a person, and either may have phpMyAdmin open on
	// the website that leaves.
	m.adminMu.Lock()
	next := m.customers.Load().clone()
	_, link, _ := m.newSetupLink()
	next.Customers = append(next.Customers, customerRecord{Username: "whmcs-1.ali", Of: "whmcs-1", Setup: &link, CreatedAt: m.now().UTC()})
	m.customers.Store(&next)
	m.adminMu.Unlock()
	var ended []string
	m.SetLoginEnded(func(login string) { ended = append(ended, login) })
	for _, again := range []bool{false, true} {
		if moved, err := m.EnsureWebsiteLogin(billingToken, siteA, "whmcs-2", "", ""); err != nil || !slices.Equal(moved.Websites, []string{siteA}) {
			t.Fatalf("move: %+v %v", moved, err)
		}
		// Asked again, it moves nothing, so it ends nothing.
		if !slices.Equal(ended, []string{"customer:whmcs-1", "customer:whmcs-1.ali"}) {
			t.Fatalf("ended (again: %t) %v", again, ended)
		}
	}
	// A website that is new to a login takes nothing from anybody.
	ended = nil
	if _, err := m.EnsureWebsiteLogin(billingToken, siteD, "whmcs-2", "", ""); err != nil || ended != nil {
		t.Fatalf("one more website: ended %v, %v", ended, err)
	}
	customers := m.customers.Load()
	if i, _ := customers.find("whmcs-1"); !slices.Equal(customers.Customers[i].Websites, []string{siteB}) {
		t.Fatalf("the old client kept it: %v", customers.Customers[i].Websites)
	}
	// Another token's login keeps what it has.
	if _, err := m.EnsureWebsiteLogin(otherToken, siteB, "whmcs-3", "", ""); !errors.Is(err, ErrWebsiteOtherLogin) {
		t.Fatalf("another token: %v", err)
	}
}

func TestWebsiteLoginStopsAtItsLimits(t *testing.T) {
	m, _, _, _, _ := signInPanel(t)
	next := m.customers.Load().clone()
	websites := make([]string, maxCustomerSites)
	for i := range websites {
		websites[i] = strings.Repeat(string("0123456789abcdef"[i/16]), 31) + string("0123456789abcdef"[i%16])
	}
	slices.Sort(websites)
	_, link, _ := m.newSetupLink()
	next.Customers = append(next.Customers, customerRecord{Username: "whmcs-9", Websites: websites, Setup: &link, CreatedAt: m.now().UTC(), Token: billingToken})
	if err := saveCustomers(m.dir, next, m.admins); err != nil {
		t.Fatal(err)
	}
	m.customers.Store(&next)
	if _, err := m.EnsureWebsiteLogin(billingToken, "ffffffffffffffffffffffffffffffff", "whmcs-9", "", ""); !errors.Is(err, ErrLoginFull) {
		t.Fatalf("65th website: %v", err)
	}
}

func TestSignInLinkSetsUpALoginATokenMade(t *testing.T) {
	m, h, clock, adminCookie, csrf := signInPanel(t)
	if _, err := m.EnsureWebsiteLogin(billingToken, siteA, "whmcs-7", "", ""); err != nil {
		t.Fatal(err)
	}
	// Only the token that made the login gets its setup link: not another
	// token, and not an admin, who has the Customers screen.
	for _, caller := range []string{otherToken, ""} {
		if _, err := m.MintSignInLink(siteA, caller); !errors.Is(err, ErrNoCustomerLogin) {
			t.Fatalf("setup link for %q: %v", caller, err)
		}
	}
	first, err := m.MintSignInLink(siteA, billingToken)
	if err != nil || !first.Setup || !strings.HasPrefix(first.URL, "https://panel.example.test/setup#") || !first.ExpiresAt.Equal(clock.now.UTC().Add(time.Hour)) {
		t.Fatalf("first click: %+v %v", first, err)
	}
	// A second click replaces the link: the first one no longer opens setup.
	second, err := m.MintSignInLink(siteA, billingToken)
	if err != nil || !second.Setup || second.URL == first.URL {
		t.Fatalf("second click: %+v %v", second, err)
	}
	w := opRequest(h, "POST", "/api/v1/session/customer-setup/begin", jsonBody(map[string]string{"token": linkToken(t, first.URL)}), nil, "")
	if w.Code != 404 {
		t.Fatalf("the replaced link still opens setup: %d", w.Code)
	}
	_, _, s := setUpCustomer(t, h, linkToken(t, second.URL), clock.now)
	if s.Username != "whmcs-7" || s.Role != "customer" {
		t.Fatalf("setup session: %+v", s)
	}
	// Set up, the next click signs in.
	if link, err := m.MintSignInLink(siteA, billingToken); err != nil || link.Setup || !strings.HasPrefix(link.URL, "https://panel.example.test/sign-in#") {
		t.Fatalf("after setup: %+v %v", link, err)
	}

	// A login an admin made keeps waiting for the admin's own link.
	createLogin(t, h, adminCookie, csrf, "bob", siteB)
	if _, err := m.MintSignInLink(siteB, billingToken); !errors.Is(err, ErrNoCustomerLogin) {
		t.Fatalf("admin-made login: %v", err)
	}
	// A login turned off gets nothing, set up or not.
	if _, err := m.EnsureWebsiteLogin(billingToken, "cccccccccccccccccccccccccccccccc", "whmcs-8", "", ""); err != nil {
		t.Fatal(err)
	}
	if w := opRequest(h, "POST", "/api/v1/session/customers/whmcs-8/state", `{"disabled":true}`, adminCookie, csrf); w.Code != 200 {
		t.Fatalf("turn off: %d %s", w.Code, w.Body.String())
	}
	if _, err := m.MintSignInLink("cccccccccccccccccccccccccccccccc", billingToken); !errors.Is(err, ErrNoCustomerLogin) {
		t.Fatalf("turned-off login: %v", err)
	}
}

// An admin's new setup link makes the login the admin's: the token can
// neither set it up from a click nor give it more websites.
func TestAnAdminsSetupLinkTakesTheLoginFromTheToken(t *testing.T) {
	m, h, _, adminCookie, csrf := signInPanel(t)
	if _, err := m.EnsureWebsiteLogin(billingToken, siteA, "whmcs-7", "", ""); err != nil {
		t.Fatal(err)
	}
	if w := opRequest(h, "POST", "/api/v1/session/customers/whmcs-7/setup-link", `{}`, adminCookie, csrf); w.Code != 200 {
		t.Fatalf("admin's setup link: %d %s", w.Code, w.Body.String())
	}
	if _, err := m.MintSignInLink(siteA, billingToken); !errors.Is(err, ErrNoCustomerLogin) {
		t.Fatalf("setup link after the admin's: %v", err)
	}
	if _, err := m.EnsureWebsiteLogin(billingToken, siteB, "whmcs-7", "", ""); !errors.Is(err, ErrLoginUsernameTaken) {
		t.Fatalf("more websites after the admin's link: %v", err)
	}
	// The website it already has is still answered as done.
	if _, err := m.EnsureWebsiteLogin(billingToken, siteA, "whmcs-7", "", ""); err != nil {
		t.Fatalf("repeat after the admin's link: %v", err)
	}
}
