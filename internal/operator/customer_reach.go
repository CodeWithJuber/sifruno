package operator

import (
	"slices"
	"time"
)

// CustomerReach is who signs in for one customer and which websites it has,
// as they are now.
type CustomerReach struct {
	// Logins are the usernames of the customer's own login and of the people
	// it added, each with when that login was made: one with the same name
	// before that was somebody else's.
	Logins map[string]time.Time
	// Websites are the hosting account IDs the customer may reach, sorted.
	Websites []string
}

// CustomerReach answers that for the customer with exactly this username. It
// is not found when there is none, and for a person a customer added: that is
// a login of the customer, not one. It reads the current snapshot, changes
// nothing and admits nobody: who may ask is the caller's to decide.
func (m *Manager) CustomerReach(username string) (CustomerReach, bool) {
	logins := m.customers.Load()
	i, found := logins.find(username)
	if !found || logins.Customers[i].Of != "" {
		return CustomerReach{}, false
	}
	out := CustomerReach{Logins: map[string]time.Time{}, Websites: slices.Clone(logins.Customers[i].Websites)}
	for _, c := range logins.Customers {
		if c.Username == username || c.Of == username {
			out.Logins[c.Username] = c.CreatedAt
		}
	}
	return out, true
}
