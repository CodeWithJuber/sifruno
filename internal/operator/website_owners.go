package operator

import "slices"

// WebsiteOwner is a customer login to write to about one of its websites.
type WebsiteOwner struct {
	Username string
	// Name is the customer's, when the admin kept one.
	Name  string
	Email string
	// SignsIn: setup is done, so the panel's address is of use to it.
	SignsIn bool
}

// WebsiteOwners answers the admin's own customers that have the website, are
// turned on and have an email address. A person a customer added is left
// out, and so is a reseller's customer: the reseller has the website too, and
// it is the reseller, not this server, who writes to its customers.
func (m *Manager) WebsiteOwners(accountID string) []WebsiteOwner {
	var out []WebsiteOwner
	for _, c := range m.customers.Load().Customers {
		if c.Of == "" && c.Under == "" && !c.Disabled && c.Email != "" && slices.Contains(c.Websites, accountID) {
			out = append(out, WebsiteOwner{Username: c.Username, Name: c.Name, Email: c.Email, SignsIn: c.ready()})
		}
	}
	return out
}

// PublicAddress is the panel's own address, such as https://panel.example.com;
// empty when it has none that another computer can open.
func (m *Manager) PublicAddress() string {
	if p := m.publicAddress.Load(); p != nil {
		return *p
	}
	return ""
}
