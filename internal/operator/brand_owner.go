package operator

import "time"

// BrandOwner says whose brand a login sees in the panel (internal/brand). It
// is the server's, unless Reseller names a reseller's own login: for that
// login, the people it added, its customers and the people those added. Since
// is when that login was made: one that gets the same name after it was
// removed is another login, and the first one's brand is not its.
type BrandOwner struct {
	Reseller string
	Since    time.Time
	// Own: the login is that reseller's, or a person's it added, and not one
	// of its customers'. Main: it is a customer's own login, not a person's.
	// Both are needed to see or change the reseller's brand as its owner
	// does; a customer is never told that there is a reseller.
	Own, Main bool
}

// BrandOwner answers for a customer login, and the server's brand for any
// other name: an admin's, none, or a login that was removed.
func (m *Manager) BrandOwner(login string) BrandOwner {
	customers := m.customers.Load()
	i, found := customers.find(login)
	if login == "" || !found {
		return BrandOwner{}
	}
	out := BrandOwner{Main: customers.Customers[i].Of == ""}
	c, found := customers.owner(customers.Customers[i])
	switch {
	case !found:
		return BrandOwner{}
	case c.Reseller != nil:
		out.Own = true
	case c.Under != "":
		if i, found = customers.find(c.Under); !found || customers.Customers[i].Reseller == nil {
			return out
		}
		c = customers.Customers[i]
	default:
		return out
	}
	out.Reseller, out.Since = c.Username, c.CreatedAt
	return out
}
