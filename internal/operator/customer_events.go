package operator

// CustomerState says whether there is a customer with exactly this username,
// and whether its login is turned off. A person a customer added is none: that
// is a login of the customer. It reads the current snapshot, changes nothing
// and admits nobody: who may ask is the caller's to decide.
func (m *Manager) CustomerState(username string) (found, disabled bool) {
	if m == nil {
		return false, false
	}
	logins := m.customers.Load()
	i, found := logins.find(username)
	if !found || logins.Customers[i].Of != "" {
		return false, false
	}
	return true, logins.Customers[i].Disabled
}

// WebsiteCustomers answers the usernames of every customer that has the
// website, sorted as the logins are: a reseller and its customer are both in
// it, also while turned off, and the people they added are not. Like
// CustomerState it only reads.
func (m *Manager) WebsiteCustomers(accountID string) []string {
	if m == nil {
		return nil
	}
	var out []string
	for _, c := range m.customers.Load().Customers {
		if c.Of == "" && c.has(accountID) {
			out = append(out, c.Username)
		}
	}
	return out
}
