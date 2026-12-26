package operator

import (
	"errors"
	"slices"
	"time"
)

// A billing system's client gets a customer login for the websites it
// pays for. The WHMCS module (integrations/whmcs) asks for it when the
// client first opens the panel from the client area: "this website belongs
// to the login whmcs-42". The call can be repeated; it changes nothing once
// the website is on that login.
//
// What it may do is narrow, because it runs on an API token's word:
//   - It never hands out a setup link. A new login is made waiting for
//     setup, with a link whose secret is thrown away; the website's
//     sign-in link (sign_in_link.go) gives the client a fresh one.
//   - It only adds a website to a login the same token made. A login an
//     admin made, or another token made, is refused, so two billing
//     systems with the same client number cannot share a login, and a
//     token cannot give itself a way into an admin's customer.
//   - It refuses a website a login made under Customers or by another
//     token already has, so the website's sign-in link keeps finding
//     exactly one login. A website on another login the same token made
//     moves: the billing system gave the service to another client, and
//     the old client must lose it.
//   - It leaves the customers of a reseller (customer_resellers.go) alone:
//     the reseller gives them their websites, so naming one is refused, also
//     when it has the website already. A reseller itself is a login like any
//     other here, but a website one of its customers has does not move.
//   - It takes a website away only by that move, and never turns a login
//     off or removes one. Suspending stays with the website, and a
//     deleted website leaves every login (ForgetWebsite).

var (
	ErrLoginUsernameInvalid = errors.New("invalid customer login username")
	ErrLoginProfileInvalid  = errors.New("invalid customer login name or email")
	ErrLoginUsernameTaken   = errors.New("the username belongs to an admin or a login no token made")
	ErrLoginOtherToken      = errors.New("another API token made this customer login")
	ErrLoginUnderReseller   = errors.New("the customer login belongs to a reseller")
	ErrWebsiteOtherLogin    = errors.New("another customer login has this website")
	ErrLoginFull            = errors.New("the customer login has the most websites it keeps")
	ErrCustomerLimit        = errors.New("the panel has the most customer logins it keeps")
)

// EnsureWebsiteLogin makes sure the login username has the website: it
// makes the login if it does not exist, adds the website if the same token
// made it, and changes nothing when the website is already on it. The
// website leaves any other login the same token made. Name and email are
// kept only when the login is made. The caller has already checked that
// the website exists.
func (m *Manager) EnsureWebsiteLogin(tokenID, accountID, username, name, email string) (CustomerLogin, error) {
	if !validManagementID(tokenID) || !accountIDPattern.MatchString(accountID) {
		return CustomerLogin{}, errors.New("a customer login is made for a website by an API token only")
	}
	if !validUsername(username) {
		return CustomerLogin{}, ErrLoginUsernameInvalid
	}
	name, nameOK := normalName(name)
	email, emailOK := normalEmail(email)
	if !nameOK || !emailOK {
		return CustomerLogin{}, ErrLoginProfileInvalid
	}
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next := m.customers.Load().clone()
	// The named login is looked at first: a reseller and its customer both
	// have a website, and the answer must not depend on which was made first.
	i, found := next.find(username)
	switch {
	case found && next.Customers[i].Under != "":
		return CustomerLogin{}, ErrLoginUnderReseller
	case found && slices.Contains(next.Customers[i].Websites, accountID):
		return next.public(next.Customers[i], m.now()), nil
	}
	var previous []int
	for j, c := range next.Customers {
		switch {
		case slices.Contains(c.Websites, accountID) && c.Token != tokenID:
			return CustomerLogin{}, ErrWebsiteOtherLogin
		case slices.Contains(c.Websites, accountID):
			previous = append(previous, j)
		}
	}
	if _, isAdmin := m.admins.find(username); isAdmin {
		return CustomerLogin{}, ErrLoginUsernameTaken
	}
	switch {
	case found && next.Customers[i].Token == "":
		return CustomerLogin{}, ErrLoginUsernameTaken
	case found && next.Customers[i].Token != tokenID:
		return CustomerLogin{}, ErrLoginOtherToken
	case found && len(next.Customers[i].Websites) >= maxCustomerSites:
		return CustomerLogin{}, ErrLoginFull
	case found:
		websites := append(next.Customers[i].Websites, accountID)
		slices.Sort(websites)
		next.Customers[i].Websites = websites
	case len(next.Customers) >= maxCustomers:
		return CustomerLogin{}, ErrCustomerLimit
	default:
		// The secret is dropped: nobody can use this link. The login waits
		// for the sign-in link to give its client a real one.
		_, link, err := m.newSetupLink()
		if err != nil {
			return CustomerLogin{}, err
		}
		next.Customers = append(next.Customers, customerRecord{Username: username, Name: name, Email: email, Websites: []string{accountID},
			Setup: &link, CreatedAt: m.now().UTC().Truncate(time.Second), Token: tokenID})
		i = len(next.Customers) - 1
	}
	// The previous client's sessions keep running, but each request reads
	// the login's websites afresh (Principal), so this one is gone at once.
	// phpMyAdmin was let into the website by its own session, so that ends
	// below, for the people the client added too.
	for _, j := range previous {
		next.Customers[j].Websites = slices.DeleteFunc(next.Customers[j].Websites, func(id string) bool { return id == accountID })
	}
	if err := saveCustomers(m.dir, next, m.admins); err != nil {
		return CustomerLogin{}, err
	}
	m.customers.Store(&next)
	for _, j := range previous {
		for _, login := range next.with(next.Customers[j].Username) {
			m.endOutside(customerLogin(login))
		}
	}
	return next.public(next.Customers[i], m.now()), nil
}
