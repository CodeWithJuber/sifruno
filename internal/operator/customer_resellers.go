package operator

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Resellers. An admin lets a customer have customers of its own: an agency, or
// someone who sells hosting. The reseller signs in as before, and adds logins
// that each reach some of its own websites; those customers see their websites
// and nothing else, as any customer.
//
//   - GET  /api/v1/session/my-customers, and POST to add one
//   - POST /api/v1/session/my-customers/{username}/websites, /profile, /state,
//     /setup-link and /delete
//   - POST /api/v1/session/customers/{username}/reseller: an admin lets a
//     customer be a reseller, or ends it.
//
// The reseller's routes are the admin's (customer_admin.go) with another gate:
// askingReseller instead of askingAdmin. So a rule for a customer login is
// written once, and what a reseller may do less is in customerAsker.
//
// An admin can also let a reseller make websites, up to a number in all and on
// plans the admin chose (reseller_websites.go).
//
// Every website of a customer under a reseller is on the reseller's own list
// too. That is why nothing else had to change to keep a customer to its
// websites: Principal reads the login's own list, as before. It is checked
// whenever the file is read or saved (validReseller).

// maxResellerCustomers bounds one reseller's customers: an admin chooses a
// number up to it.
const maxResellerCustomers = 100

// maxResellerPlans is as many as a server has (plans.MaxPlans).
const maxResellerPlans = 50

// ResellerGrant is on the login of a customer that is a reseller: how many
// customers it may have, 1 to 100. People those customers add do not count.
//
// Websites is how many websites it may have in all, given or made, before it
// can make no more; 0 lets it make none, and an admin can still give it more.
// Plans are the IDs of the plans it may put a new one on. Both are left out
// of the file while Websites is 0.
type ResellerGrant struct {
	Customers int      `json:"customers"`
	Websites  int      `json:"websites,omitempty"`
	Plans     []string `json:"plans,omitempty"`
}

func (g ResellerGrant) clone() *ResellerGrant {
	g.Plans = slices.Clone(g.Plans)
	return &g
}

// valid reports whether an admin can have chosen this. A plan's ID has the
// form of an account's.
func (g ResellerGrant) valid() bool {
	if g.Customers < 1 || g.Customers > maxResellerCustomers || g.Websites < 0 || g.Websites > maxCustomerSites ||
		(g.Websites > 0) != (len(g.Plans) > 0) || len(g.Plans) > maxResellerPlans {
		return false
	}
	return slices.IsSorted(g.Plans) && len(slices.Compact(slices.Clone(g.Plans))) == len(g.Plans) &&
		!slices.ContainsFunc(g.Plans, func(id string) bool { return !accountIDPattern.MatchString(id) })
}

// PlansCheck answers the IDs of the plans on this server. The API sets it
// (CheckPlansWith), so an admin lets a reseller use real plans only.
type PlansCheck func(context.Context) ([]string, error)

// CheckPlansWith sets the check for the plans an admin lets a reseller use.
func (m *Manager) CheckPlansWith(check PlansCheck) { m.plansCheck.Store(&check) }

// customersUnder are the reseller's customers, by username.
func (f *customerFile) customersUnder(reseller string) []string {
	out := []string{}
	for _, c := range f.Customers {
		if c.Under != "" && c.Under == reseller {
			out = append(out, c.Username)
		}
	}
	slices.Sort(out)
	return out
}

// resellerFull reports whether the reseller has as many customers as it may.
func (f *customerFile) resellerFull(reseller string) bool {
	i, found := f.find(reseller)
	return !found || f.Customers[i].Reseller == nil || len(f.customersUnder(reseller)) >= f.Customers[i].Reseller.Customers
}

// resellerHasAll reports whether c, a customer under a reseller, is under a
// login that is one, and has no website the reseller does not have.
func (f *customerFile) resellerHasAll(c customerRecord) bool {
	i, found := f.find(c.Under)
	return found && f.Customers[i].Reseller != nil &&
		!slices.ContainsFunc(c.Websites, func(id string) bool { return !slices.Contains(f.Customers[i].Websites, id) })
}

// validReseller checks what a stored login must be as a reseller, as a
// reseller's customer, or as neither.
func (f *customerFile) validReseller(c customerRecord) bool {
	switch {
	case c.Of != "":
		return c.Reseller == nil && c.Under == ""
	case c.Under != "":
		return c.Reseller == nil && f.resellerHasAll(c)
	case c.Reseller != nil:
		return c.Reseller.valid() && len(f.customersUnder(c.Username)) <= c.Reseller.Customers
	}
	return true
}

// customerAsker is who asks to read or change customer logins: an admin, for
// every login on this server, or a reseller, for its own customers. One that
// is neither has none.
type customerAsker struct {
	id       string
	session  activeSession
	admin    bool
	reseller string
	// capacity is how many customer logins there may be: on this server, or
	// under the reseller.
	capacity int
}

// has reports whether the login c is one that who may read and change.
func (who customerAsker) has(c customerRecord) bool {
	return who.admin || who.reseller != "" && c.Under == who.reseller
}

// customerGate admits a request about customer logins and says who asks, or
// answers it and returns false.
type customerGate func(w http.ResponseWriter, r *http.Request, mutation bool) (customerAsker, bool)

// customerRoute is a route about customer logins behind its gate.
func customerRoute(gate customerGate, handler func(http.ResponseWriter, *http.Request, customerAsker)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if who, ok := gate(w, r, r.Method == http.MethodPost); ok {
			handler(w, r, who)
		}
	}
}

// askingAdmin admits an admin's own session.
func (m *Manager) askingAdmin(w http.ResponseWriter, r *http.Request, mutation bool) (customerAsker, bool) {
	id, a, ok := m.managementAuthorization(w, r, mutation)
	return customerAsker{id: id, session: a, admin: ok, capacity: maxCustomers}, ok
}

// askingReseller admits a reseller's own login: not a person it added, nor a
// customer that is no reseller. An admin viewing the panel as the reseller
// reads what it reads, and changes nothing here.
func (m *Manager) askingReseller(w http.ResponseWriter, r *http.Request, mutation bool) (customerAsker, bool) {
	_, id, a, ok := m.checkSession(w, r, mutation)
	if !ok {
		return customerAsker{}, false
	}
	switch {
	case a.viewAs != "" && mutation:
		WriteError(w, 403, "admin_only", viewingAsRefusal)
		return customerAsker{}, false
	case a.viewAs == "" && !a.customer:
		WriteError(w, 403, "customer_only", "This list belongs to a reseller's own login. You find every customer on the Customers page.")
		return customerAsker{}, false
	}
	p, ok := m.sessionPrincipal(w, id, a)
	if !ok {
		return customerAsker{}, false
	}
	customers := m.customers.Load()
	i, found := customers.find(p.Customer)
	switch {
	case !found || customers.Customers[i].Reseller == nil:
		WriteError(w, 403, "reseller_only", "Your login has no customers of its own. Ask your host if you want to give logins to your own customers.")
		return customerAsker{}, false
	case p.Login != p.Customer:
		WriteError(w, 403, "main_login_only", "Only the login that added you can see and change its customers. Ask whoever sent you your setup link.")
		return customerAsker{}, false
	}
	return customerAsker{id: id, session: a, reseller: p.Login, capacity: customers.Customers[i].Reseller.Customers}, true
}

// customersLocked gives who asks a copy of the customers to change, or answers
// the request and returns false. A reseller's login is read again: an admin
// can have ended the grant since the gate, and that alone ends no session.
// commitCustomersLocked does the same for the session. Called with adminMu
// held.
func (m *Manager) customersLocked(w http.ResponseWriter, who customerAsker) (customerFile, bool) {
	next := m.customers.Load().clone()
	if who.admin {
		return next, true
	}
	i, found := next.find(who.reseller)
	if !found || !next.canSignIn(next.Customers[i]) || next.Customers[i].Reseller == nil {
		writeLoginChanged(w)
		return customerFile{}, false
	}
	return next, true
}

// keepsWithReseller answers the request and returns false when c, as it would
// be, has a website its reseller does not have. A reseller gets one answer for
// every such website, on this server or not, so it learns of none.
func keepsWithReseller(w http.ResponseWriter, next *customerFile, who customerAsker, c customerRecord) bool {
	switch {
	case c.Under == "" || next.resellerHasAll(c):
		return true
	case who.admin:
		WriteError(w, 409, "not_resellers_website", fmt.Sprintf("%s is a customer of the reseller %s, who does not have one of the chosen websites, so nothing changed. Give that website to %s first, then to %s.", c.Username, c.Under, c.Under, c.Username))
	default:
		WriteError(w, 422, "unknown_website", "One of the chosen websites is not on your own list. Reload the page and choose again.")
	}
	return false
}

// resellersUsername says why a reseller cannot give its customer this
// username, or "". A name with a dot reads as a person whom another customer
// added (customer_people.go), and whmcs-<client ID> is the login the billing
// system makes for a client: with that name taken, the client's first sign-in
// is refused (website_login.go). web/src/lib/customers-api.ts says the same.
func resellersUsername(username string) string {
	switch {
	case strings.Contains(username, "."):
		return "A dot in a username is for the people whom a customer adds, so nobody was added. Choose one without a dot, for example with a dash."
	case strings.HasPrefix(username, "whmcs-"):
		return "Usernames that start with whmcs- are kept for your host's billing system, so nobody was added. Choose another one."
	}
	return ""
}

// customersKeepWebsites answers the request and returns false when the
// reseller, as it would be, no longer has a website one of its customers has.
func customersKeepWebsites(w http.ResponseWriter, next *customerFile, reseller string) bool {
	names := next.customersUnder(reseller)
	names = slices.DeleteFunc(names, func(username string) bool {
		i, _ := next.find(username)
		return next.resellerHasAll(next.Customers[i])
	})
	if len(names) == 0 {
		return true
	}
	// A login keeps at least one website, so its only one goes with the login.
	named, first := "its customer "+names[0], names[0]+" first, or remove that login if it is its only website"
	if len(names) > 1 {
		named, first = fmt.Sprintf("its customer %s and %d more", names[0], len(names)-1), "them first, or remove a login that has no other website"
	}
	WriteError(w, 409, "website_with_customer", fmt.Sprintf("A website you are taking from %s is still with %s, so nothing changed. Take it from %s, then from %s.", reseller, named, first, reseller))
	return false
}

// countCustomers is a number of customers in words.
func countCustomers(n int) string {
	if n == 1 {
		return "1 customer"
	}
	return fmt.Sprintf("%d customers", n)
}

// readGrant reads what an admin lets a reseller have, nil for no reseller any
// more, or answers the request and returns false.
func (m *Manager) readGrant(w http.ResponseWriter, r *http.Request) (*ResellerGrant, bool) {
	var input struct {
		Customers *int     `json:"customers"`
		Websites  int      `json:"websites"`
		Plans     []string `json:"plans"`
	}
	if !decodeJSONWithin(w, r, &input, false, customerBodyBytes) {
		return nil, false
	}
	switch {
	case input.Customers == nil || *input.Customers < 0 || *input.Customers > maxResellerCustomers:
		WriteError(w, 422, "invalid_request", "Choose how many customers the reseller may have: 1 to 100. 0 makes the login no reseller.")
		return nil, false
	case input.Websites < 0 || input.Websites > maxCustomerSites:
		WriteError(w, 422, "invalid_websites", "Choose how many websites the reseller may have in all: 1 to 64, as many as one login can. 0 lets it make none.")
		return nil, false
	case input.Websites > 0 && len(input.Plans) == 0:
		WriteError(w, 422, "invalid_plans", "Choose at least one plan for the websites the reseller makes, or let it make none.")
		return nil, false
	case *input.Customers == 0 && input.Websites > 0:
		WriteError(w, 422, "invalid_request", "A login that is no reseller makes no websites. Choose how many customers it may have: 1 to 100.")
		return nil, false
	case input.Websites == 0 && len(input.Plans) > 0:
		WriteError(w, 422, "invalid_plans", "The plans are for the websites the reseller makes. Choose how many it may have in all: 1 to 64.")
		return nil, false
	case *input.Customers == 0:
		return nil, true
	}
	grant := ResellerGrant{Customers: *input.Customers, Websites: input.Websites, Plans: slices.Clone(input.Plans)}
	slices.Sort(grant.Plans)
	grant.Plans = slices.Compact(grant.Plans)
	if !grant.valid() {
		WriteError(w, 422, "invalid_plans", unknownPlans)
		return nil, false
	}
	return &grant, m.plansExist(w, r, grant.Plans)
}

const unknownPlans = "One of the chosen plans is not on this server any more, so nothing changed. Reload the page and choose again."

// plansExist answers the request and returns false when a plan is not on this
// server, or that cannot be told.
func (m *Manager) plansExist(w http.ResponseWriter, r *http.Request, ids []string) bool {
	check := m.plansCheck.Load()
	if len(ids) == 0 || check == nil || *check == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	have, err := (*check)(ctx)
	if err != nil {
		WriteError(w, 503, "operator_unavailable", "The plans on this server could not be read, so nothing changed. Check the panel's disk, then try again.")
		return false
	}
	if slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(have, id) }) {
		WriteError(w, 422, "invalid_plans", unknownPlans)
		return false
	}
	return true
}

// setReseller lets a customer have customers of its own, changes how many it
// may have and which websites it may make, or with 0 customers ends it. It
// ends no session: the reseller's page is there, or gone, at its next request.
// Fewer websites than it has only stops new ones.
func (m *Manager) setReseller(w http.ResponseWriter, r *http.Request, who customerAsker) {
	grant, ok := m.readGrant(w, r)
	if !ok {
		return
	}
	n := 0
	if grant != nil {
		n = grant.Customers
	}
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next, i, ok := m.customerTargetLocked(w, r, who)
	if !ok {
		return
	}
	c := &next.Customers[i]
	has := len(next.customersUnder(c.Username))
	switch {
	case c.Of != "":
		WriteError(w, 409, "customers_person", "This person signs in for a customer, so nothing changed. Make that customer the reseller instead.")
		return
	case c.Under != "":
		WriteError(w, 409, "resellers_customer", fmt.Sprintf("%s is a customer of the reseller %s, so it cannot be a reseller itself and nothing changed. Give the person another login, which you make yourself.", c.Username, c.Under))
		return
	case n == 0 && has > 0:
		WriteError(w, 409, "reseller_has_customers", fmt.Sprintf("%s still has %s, so it stays a reseller. Remove those logins first, then try again.", c.Username, countCustomers(has)))
		return
	case n < has:
		WriteError(w, 409, "reseller_has_customers", fmt.Sprintf("%s has %s already, so nothing changed. Choose at least %d, or remove some of those logins first.", c.Username, countCustomers(has), has))
		return
	}
	c.Reseller = grant
	if !m.commitCustomersLocked(w, who.id, who.session, next) {
		return
	}
	writeJSON(w, next.public(*c, m.now()))
}
