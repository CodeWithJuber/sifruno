package operator

import "time"

// CustomerHost says whose customer a customer is: the server's admin's, or a
// reseller's. What a customer asks its host from the panel goes to that one
// only (internal/api's customer_requests.go).
type CustomerHost struct {
	Username, Name string
	// Since is when the login was made: one with the same username before
	// that was somebody else's.
	Since time.Time
	// Reseller: the host is a reseller. The customer is never told so.
	Reseller bool
	// Under is that reseller's username and UnderSince when its login was
	// made. Under is empty when the reseller is not there.
	Under      string
	UnderSince time.Time
	// Off: that reseller's sign-in is turned off, so it reads nothing now.
	Off bool
}

// CustomerHost answers for the customer with exactly this username. It is not
// found when there is none, and for a person a customer added: that is a
// login of the customer, not one. It reads the current snapshot, changes
// nothing and admits nobody: who may ask is the caller's to decide.
func (m *Manager) CustomerHost(username string) (CustomerHost, bool) {
	logins := m.customers.Load()
	i, found := logins.find(username)
	if !found || logins.Customers[i].Of != "" {
		return CustomerHost{}, false
	}
	c := logins.Customers[i]
	// Under alone decides, whether or not that reseller is still there.
	host := CustomerHost{Username: c.Username, Name: c.Name, Since: c.CreatedAt, Reseller: c.Under != ""}
	if j, found := logins.find(c.Under); host.Reseller && found && logins.Customers[j].Reseller != nil {
		host.Under, host.UnderSince, host.Off = c.Under, logins.Customers[j].CreatedAt, logins.Customers[j].Disabled
	}
	return host, true
}

// ResellerLogin is a reseller's own login, to write to about its customers
// and to say that it is one.
type ResellerLogin struct {
	Username, Name string
	Since          time.Time
	// Email is empty when the login has none or is turned off.
	Email string
	// SignsIn: setup is done, so the panel's address is of use to it.
	SignsIn bool
}

// ResellerLogin answers for the reseller with exactly this username: a
// customer that an admin gave customers of its own, and neither a person it
// added nor a customer it has. Like CustomerHost it only reads.
func (m *Manager) ResellerLogin(username string) (ResellerLogin, bool) {
	logins := m.customers.Load()
	i, found := logins.find(username)
	if !found || logins.Customers[i].Of != "" || logins.Customers[i].Reseller == nil {
		return ResellerLogin{}, false
	}
	c := logins.Customers[i]
	out := ResellerLogin{Username: c.Username, Name: c.Name, Since: c.CreatedAt, SignsIn: c.ready()}
	if !c.Disabled {
		out.Email = c.Email
	}
	return out, true
}

// CustomerHasWebsite says whether the customer with exactly this username has
// the website now, so that it can read what the host answers about it. Like
// CustomerHost it only reads.
func (m *Manager) CustomerHasWebsite(username, accountID string) bool {
	logins := m.customers.Load()
	i, found := logins.find(username)
	return found && logins.Customers[i].Of == "" && logins.Customers[i].has(accountID)
}
