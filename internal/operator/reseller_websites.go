package operator

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Websites a reseller makes. An admin lets it make some, up to a number in
// all and on plans the admin chose (ResellerGrant). The wizard makes them
// (internal/wizard), and asks here twice: may this login have one more now
// (AdmitWebsite), and, when the website exists, whose it becomes
// (GiveWebsite, and GiveCopy for a test copy that an admin makes). Both read the login as it is at that moment: minutes lie
// between them, and an admin can have changed or removed it.

// NewWebsite is a website a reseller's own login asked the panel to make.
type NewWebsite struct {
	// Login and Since name the login (Principal): a name alone can belong to
	// somebody else by the time the website is ready.
	Login string
	Since time.Time
	// Customer is the reseller's customer it is for, or "".
	Customer string
	// CopyOf is the hosting account of the website it is a test copy of, or
	// "". The login must have that one, and the copy goes to those of its
	// customers who have it.
	CopyOf string
}

// WebsiteRefusal says why a reseller's website is not made, to the reseller.
// Field is the form's field it is about, or "".
type WebsiteRefusal struct {
	Status        int
	Field, Detail string
}

func (e *WebsiteRefusal) Error() string { return e.Detail }

// makes is what the login may make; nothing for one that is no reseller.
func (c customerRecord) makes() ResellerGrant {
	if c.Reseller == nil {
		return ResellerGrant{}
	}
	return *c.Reseller.clone()
}

// reseller finds the login that asked, as it is now.
func (f *customerFile) reseller(site NewWebsite) (int, bool) {
	i, found := f.find(site.Login)
	return i, found && f.Customers[i].CreatedAt.Equal(site.Since) && f.Customers[i].Reseller != nil
}

// hasCustomer reports whether username is a customer of this reseller.
func (f *customerFile) hasCustomer(reseller, username string) (int, bool) {
	i, found := f.find(username)
	return i, found && f.Customers[i].Under == reseller
}

// AdmitWebsite says whether the login may have one more website now, on the
// plan with this ID, for the customer it names. take is told how many it has
// and how many it may have, and takes the website's place, or refuses, before
// anything else about any login changes: so two requests at once cannot pass
// the number. take must be quick and must not call the manager. A refusal is
// a *WebsiteRefusal, or what take answered.
func (m *Manager) AdmitWebsite(site NewWebsite, plan string, take func(has, most int) error) error {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	customers := m.customers.Load()
	i, found := customers.reseller(site)
	if !found || !customers.canSignIn(customers.Customers[i]) {
		return &WebsiteRefusal{Status: 409, Detail: "Your login changed while this was being checked, so no website was started. Reload the page and try again."}
	}
	c := customers.Customers[i]
	switch {
	case site.CopyOf != "" && !c.has(site.CopyOf):
		return &WebsiteRefusal{Status: 404, Detail: "This website is not on your list any more, so no test copy was started. Reload the page."}
	case c.Reseller.Websites == 0:
		return &WebsiteRefusal{Status: 403, Detail: "Your login does not make websites, so none was started. Ask your host for a website."}
	case !slices.Contains(c.Reseller.Plans, plan):
		return &WebsiteRefusal{Status: 422, Field: "plan", Detail: "This plan is not one of yours, so no website was started. Choose one from the list."}
	}
	if site.Customer != "" {
		if _, own := customers.hasCustomer(c.Username, site.Customer); !own {
			return &WebsiteRefusal{Status: 422, Field: "customer", Detail: "That customer is not on your list. It may have been removed. No website was started. Reload the page and choose again."}
		}
	}
	return take(len(c.Websites), c.Reseller.Websites)
}

// WebsiteGiven is whose lists a new website is on. When it is on none, Why
// says so to an admin.
type WebsiteGiven struct {
	Reseller, Customer bool
	Why                string
}

// GiveWebsite puts a website that was made for a reseller on its list, and on
// its customer's when it was made for one that is still its own, in one
// change of the file. The website stays with the admin alone when the login
// cannot have it any more. Asked again for the same website it changes
// nothing, so a panel that stopped after the change can ask again. An error
// means that nothing was saved.
func (m *Manager) GiveWebsite(site NewWebsite, accountID string) (WebsiteGiven, error) {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next := m.customers.Load().clone()
	i, found := next.reseller(site)
	kept := func(why string) (WebsiteGiven, error) {
		return WebsiteGiven{Why: fmt.Sprintf("%s asked for this website, but %s. Nobody has it on a list: give it to a customer on the Customers page.", site.Login, why)}, nil
	}
	if j, known := next.find(site.Login); !known || !next.Customers[j].CreatedAt.Equal(site.Since) {
		return kept("that login was removed before it was ready")
	}
	switch {
	case !found:
		return kept("that login was no reseller any more when it was ready")
	case !next.turnedOn(next.Customers[i]):
		return kept("that login was turned off when it was ready")
	case site.CopyOf != "" && !next.Customers[i].has(site.CopyOf):
		return kept("that login did not have the website it is a copy of any more when it was ready")
	case !next.Customers[i].gets(accountID):
		return kept(fmt.Sprintf("that login already had %d websites, as many as one can have, when it was ready", maxCustomerSites))
	}
	given := WebsiteGiven{Reseller: true}
	if j, own := next.hasCustomer(site.Login, site.Customer); own {
		given.Customer = next.Customers[j].gets(accountID)
	}
	if site.CopyOf != "" {
		for j := range next.Customers {
			if c := &next.Customers[j]; c.Under == site.Login && c.has(site.CopyOf) && c.gets(accountID) {
				given.Customer = true
			}
		}
	}
	if err := saveCustomers(m.dir, next, m.admins); err != nil {
		return WebsiteGiven{}, err
	}
	m.customers.Store(&next)
	return given, nil
}

// GiveCopy puts a test copy that an admin made of a website on the list of
// everybody who has that website, in one change of the file. why says to an
// admin whose list was full, or is "". As with GiveWebsite, asking again
// changes nothing, and an error means that nothing was saved.
func (m *Manager) GiveCopy(source, accountID string) (why string, err error) {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next := m.customers.Load().clone()
	given, full := false, []string{}
	give := func(reseller bool) {
		for i := range next.Customers {
			c := &next.Customers[i]
			if (c.Under == "") != reseller || !c.has(source) {
				continue
			}
			// A reseller has every website its customers have.
			if above, found := next.find(c.Under); !reseller && (!found || !next.Customers[above].has(accountID)) || !c.gets(accountID) {
				full = append(full, c.Username)
				continue
			}
			given = true
		}
	}
	give(true)
	give(false)
	if given {
		if err = saveCustomers(m.dir, next, m.admins); err != nil {
			return "", err
		}
		m.customers.Store(&next)
	}
	if len(full) > 0 {
		why = fmt.Sprintf("Not on the list of %s, who has the website it is a copy of: a login can have %d websites at most, and that list was full.", strings.Join(full, ", "), maxCustomerSites)
	}
	return why, nil
}

// has reports whether the website is on the login's list.
func (c customerRecord) has(accountID string) bool {
	_, has := slices.BinarySearch(c.Websites, accountID)
	return has
}

// gets puts the website on the login's list, and reports whether it is there.
func (c *customerRecord) gets(accountID string) bool {
	at, has := slices.BinarySearch(c.Websites, accountID)
	if has {
		return true
	}
	if len(c.Websites) >= maxCustomerSites {
		return false
	}
	c.Websites = slices.Insert(c.Websites, at, accountID)
	return true
}
