package operator

import "time"

// CustomerHost says whose customer a customer is: the server's admin's, or a
// reseller's. What a customer asks its host from the panel reaches the admin
// only, so a reseller's customer cannot ask there (internal/api's
// customer_requests.go).
type CustomerHost struct {
	Username, Name string
	// Since is when the login was made: one with the same username before
	// that was somebody else's.
	Since time.Time
	// Reseller: the host is a reseller. The customer is never told so; its
	// own panel only leaves the form out.
	Reseller bool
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
	return CustomerHost{Username: c.Username, Name: c.Name, Since: c.CreatedAt, Reseller: c.Under != ""}, true
}

// CustomerHasWebsite says whether the customer with exactly this username has
// the website now, so that it can read what the host answers about it. Like
// CustomerHost it only reads.
func (m *Manager) CustomerHasWebsite(username, accountID string) bool {
	logins := m.customers.Load()
	i, found := logins.find(username)
	return found && logins.Customers[i].Of == "" && logins.Customers[i].has(accountID)
}
