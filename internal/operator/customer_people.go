package operator

import (
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// A customer's people: others who sign in for the same customer, such as the
// staff of an agency, each with its own password, authenticator and passkeys.
// A person reaches exactly the customer's websites and does there what the
// customer does, under its own name; it has no websites of its own, and does
// not add or remove people. The customer's own login does that, and an admin
// does it for any customer on the Customers page.
//
//   - GET  /api/v1/session/people: who they are. Never a hash or a link.
//   - POST /api/v1/session/people/{username}/add
//   - POST /api/v1/session/people/{username}/setup-link: a new link, which
//     also resets a working login.
//   - POST /api/v1/session/people/{username}/remove
//   - POST /api/v1/session/customers/{username}/people: an admin adds one. The
//     admin's other routes for a customer login work on a person's too.
//
// A stolen session cookie alone changes nothing on the customer's own routes:
// each change carries the customer's password and a current code, or a passkey,
// as changing the admins does (admin_manage.go).
//
// A person's username is the customer's, a dot and a name: bakery.ali. So it
// says whose person acted wherever a name is recorded, and a customer who adds
// people learns nothing about other customers' usernames. An admin's or an
// older customer's own login may have such a name; adding that one is refused
// as taken.

// maxPeople bounds one customer's people, so that a customer with no customers
// of its own cannot use up the logins this panel keeps, nor the sessions
// customers share (maxCustomerSessions). A reseller can: with 100 customers,
// each with its people, it fills the 500 logins. An admin decides its number.
const maxPeople = 10

var personName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]+$`)

// CustomerPerson is what the panel shows about a person a customer added.
type CustomerPerson struct {
	Username string `json:"username"`
	Name     string `json:"name"`
	// Disabled says an admin turned this login off.
	Disabled bool `json:"disabled"`
	// Setup is "done", "pending" (the link works) or "expired".
	Setup          string     `json:"setup"`
	SetupExpiresAt *time.Time `json:"setup_expires_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

type CustomerPeople struct {
	Items    []CustomerPerson `json:"items"`
	Capacity int              `json:"capacity"`
}

// PersonSetupLink answers a new person and a new setup link. It is the only
// place the link appears; the server keeps only its hash.
type PersonSetupLink struct {
	CustomerPerson
	SetupLink string `json:"setup_link"`
}

func (c customerRecord) person(now time.Time) CustomerPerson {
	out := CustomerPerson{Username: c.Username, Name: c.Name, Disabled: c.Disabled, Setup: "done", CreatedAt: c.CreatedAt}
	if c.Setup != nil {
		expires := c.Setup.ExpiresAt
		out.SetupExpiresAt, out.Setup = &expires, "pending"
		if !now.Before(expires) {
			out.Setup = "expired"
		}
	}
	return out
}

// people are the people the customer added, by username.
func (f *customerFile) people(customer string, now time.Time) []CustomerPerson {
	out := []CustomerPerson{}
	for _, c := range f.Customers {
		if c.Of == customer {
			out = append(out, c.person(now))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Username < out[j].Username })
	return out
}

// with is the login and the people it added: who stops when it does.
func (f *customerFile) with(username string) []string {
	out := []string{username}
	for _, c := range f.Customers {
		if c.Of == username {
			out = append(out, c.Username)
		}
	}
	return out
}

// validPerson checks what a stored person must be beyond a login: one of a
// customer that is there and is nobody's person itself, named after it, with
// no websites and no API token.
func (f *customerFile) validPerson(c customerRecord) bool {
	owner, found := f.owner(c)
	name, named := strings.CutPrefix(c.Username, c.Of+".")
	return found && owner.Of == "" && named && personName.MatchString(name) && len(c.Websites) == 0 && c.Token == "" && len(f.with(c.Of)) <= maxPeople+1
}

// addPersonTo adds a person who waits for a setup link, or answers the request
// and returns false. Called with adminMu held.
func (m *Manager) addPersonTo(w http.ResponseWriter, next *customerFile, customer, username, name string, link setupLink) bool {
	short, named := strings.CutPrefix(username, customer+".")
	_, isAdmin := m.admins.find(username)
	_, isCustomer := next.find(username)
	switch {
	case !named || !personName.MatchString(short) || !validUsername(username):
		WriteError(w, 422, "invalid_username", "Choose at least 2 lowercase letters, digits, dashes or underscores, starting with a letter or a digit. The whole sign-in name, "+customer+". and what you choose, has at most 32 characters.")
	case isAdmin || isCustomer:
		WriteError(w, 409, "username_taken", "Someone already signs in with this name. Choose another one.")
	case len(next.with(customer)) > maxPeople:
		WriteError(w, 409, "people_limit", "There are 10 people already, the most one customer has. Remove one who no longer needs to sign in, then try again.")
	case len(next.Customers) >= maxCustomers:
		WriteError(w, 409, "customer_limit", "This panel already has 500 customer logins, the most it keeps, so nobody was added. An admin of this server must remove one that is no longer used first.")
	default:
		next.Customers = append(next.Customers, customerRecord{Username: username, Name: name, Of: customer, Websites: []string{}, Setup: &link, CreatedAt: m.now().UTC().Truncate(time.Second)})
		return true
	}
	return false
}

// endLoginsLocked ends the sessions of these customer logins, what they have
// open outside the panel and their half-finished setups; with viewers, admins viewing the panel as one go back
// to their own view. Called with adminMu held.
func (m *Manager) endLoginsLocked(usernames []string, viewers bool) {
	m.mu.Lock()
	for _, username := range usernames {
		m.dropPendingLocked(username)
		m.endCustomerSessionsLocked(username, viewers)
	}
	m.mu.Unlock()
	for _, username := range usernames {
		m.endOutside(customerLogin(username))
	}
}

// peopleAuthorization admits a customer's own login only: not a person it
// added, not an admin, and not an admin viewing the panel as the customer.
func (m *Manager) peopleAuthorization(w http.ResponseWriter, r *http.Request, mutation bool) (string, activeSession, bool) {
	_, id, a, ok := m.checkSession(w, r, mutation)
	if !ok {
		return "", activeSession{}, false
	}
	switch {
	case a.viewAs != "":
		WriteError(w, 403, "admin_only", viewingAsRefusal)
		return "", activeSession{}, false
	case !a.customer:
		WriteError(w, 403, "customer_only", "This list belongs to a customer's own login. Add people to a customer on the Customers page.")
		return "", activeSession{}, false
	}
	p, ok := m.sessionPrincipal(w, id, a)
	if !ok {
		return "", activeSession{}, false
	}
	if p.Customer != p.Login {
		WriteError(w, 403, "main_login_only", "Only the login that added you can add or remove people. Ask whoever sent you your setup link.")
		return "", activeSession{}, false
	}
	return id, a, true
}

func (m *Manager) listPeople(w http.ResponseWriter, r *http.Request) {
	_, a, ok := m.peopleAuthorization(w, r, false)
	if !ok {
		return
	}
	writeJSON(w, CustomerPeople{Items: m.customers.Load().people(a.username, m.now()), Capacity: maxPeople})
}

// peopleChange edits a copy of the customers for the customer who asked, or
// answers the request and returns false. It is called with adminMu held, and
// more than once.
type peopleChange func(next *customerFile, customer string) bool

// changePeople admits and confirms one change to a customer's people, makes
// and saves it, and returns the customers after it. It answers the request
// when it does not. body is what the request holds: a proof, and for a new
// person a name.
func (m *Manager) changePeople(w http.ResponseWriter, r *http.Request, body any, proof *adminProof, change peopleChange) (customerFile, bool) {
	id, a, ok := m.peopleAuthorization(w, r, true)
	if !ok || !decodeJSONWithin(w, r, body, false, passkeyBodyBytes) || !proof.one(w) {
		return customerFile{}, false
	}
	// Try the change on a copy that is thrown away: what would be refused
	// anyway should not use up a code first.
	m.adminMu.Lock()
	trial := m.customers.Load().clone()
	ok = change(&trial, a.username)
	m.adminMu.Unlock()
	if !ok {
		return customerFile{}, false
	}
	checked, ok := m.checkProof(w, r, a, *proof)
	if !ok {
		return customerFile{}, false
	}
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next := m.customers.Load().clone()
	i, found := next.find(a.username)
	if !found || !next.canSignIn(next.Customers[i]) {
		writeLoginChanged(w)
		return customerFile{}, false
	}
	if !proof.passkey() {
		_, totp, _, ok := m.confirmCodeLocked(w, id, a, checked, proof.TOTPCode)
		if !ok {
			return customerFile{}, false
		}
		next.Customers[i].TOTP = totp // Saved with the change, so the code is used up.
	}
	// commitCustomersLocked checks that the session is still live.
	if !change(&next, a.username) || !m.commitCustomersLocked(w, id, a, next) {
		return customerFile{}, false
	}
	m.endLoginsLocked([]string{r.PathValue("username")}, false)
	return next, true
}

// findPerson finds the person the address names among the customer's own, or
// answers that there is none.
func findPerson(w http.ResponseWriter, r *http.Request, next *customerFile, customer string) (int, bool) {
	i, found := next.find(r.PathValue("username"))
	if !found || next.Customers[i].Of != customer {
		WriteError(w, 404, "person_not_found", "That person is not on your list. They may have been removed. Reload the page.")
		return -1, false
	}
	return i, true
}

// changePersonWithLink makes a change that gives the named person a new setup
// link, and answers with that link.
func (m *Manager) changePersonWithLink(w http.ResponseWriter, r *http.Request, body any, proof *adminProof, change func(next *customerFile, customer string, link setupLink) bool) {
	token, link, err := m.newSetupLink()
	if err != nil {
		WriteError(w, 503, "operator_unavailable", "The link could not be made, so nothing changed. Try again in a minute.")
		return
	}
	next, ok := m.changePeople(w, r, body, proof, func(next *customerFile, customer string) bool { return change(next, customer, link) })
	if !ok {
		return
	}
	i, _ := next.find(r.PathValue("username"))
	writeJSON(w, PersonSetupLink{CustomerPerson: next.Customers[i].person(m.now()), SetupLink: m.setupLinkURL(token)})
}

func (m *Manager) addPerson(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		adminProof
	}
	m.changePersonWithLink(w, r, &body, &body.adminProof, func(next *customerFile, customer string, link setupLink) bool {
		name, _, ok := checkProfile(w, body.Name, "")
		return ok && m.addPersonTo(w, next, customer, r.PathValue("username"), name, link)
	})
}

// newPersonSetupLink replaces a person's setup link, or puts one in the place
// of a working login: its password, authenticator, passkeys and sessions end.
// One an admin turned off stays off.
func (m *Manager) newPersonSetupLink(w http.ResponseWriter, r *http.Request) {
	var proof adminProof
	m.changePersonWithLink(w, r, &proof, &proof, func(next *customerFile, customer string, link setupLink) bool {
		i, found := findPerson(w, r, next, customer)
		if !found {
			return false
		}
		c := &next.Customers[i]
		c.Password, c.TOTP, c.Setup, c.loginPasskeys = nil, nil, &link, loginPasskeys{}
		return true
	})
}

// removePerson removes a person: its login, passkeys, sessions and setup link
// end.
func (m *Manager) removePerson(w http.ResponseWriter, r *http.Request) {
	var proof adminProof
	var removed CustomerPerson
	if _, ok := m.changePeople(w, r, &proof, &proof, func(next *customerFile, customer string) bool {
		i, found := findPerson(w, r, next, customer)
		if !found {
			return false
		}
		removed = next.Customers[i].person(m.now())
		next.Customers = slices.Delete(next.Customers, i, i+1)
		return true
	}); ok {
		writeJSON(w, removed)
	}
}

// addPersonForCustomer is an admin adding a person to a customer. Like the
// admin's other routes for customer logins it needs no password again: whoever
// has an admin's session can make a customer login already.
func (m *Manager) addPersonForCustomer(w http.ResponseWriter, r *http.Request, who customerAsker) {
	var input struct {
		Username string `json:"username"`
		Name     string `json:"name"`
	}
	if !decodeJSONWithin(w, r, &input, false, customerBodyBytes) {
		return
	}
	name, _, ok := checkProfile(w, input.Name, "")
	if !ok {
		return
	}
	token, link, err := m.newSetupLink()
	if err != nil {
		WriteError(w, 503, "operator_unavailable", "The login could not be made right now. Nothing changed. Try again.")
		return
	}
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next, i, ok := m.customerTargetLocked(w, r, who)
	if !ok {
		return
	}
	if next.Customers[i].Of != "" {
		WriteError(w, 409, "customers_person", "This person belongs to a customer, and has no people of their own. Add the new person to that customer instead.")
		return
	}
	if !m.addPersonTo(w, &next, next.Customers[i].Username, input.Username, name, link) || !m.commitCustomersLocked(w, who.id, who.session, next) {
		return
	}
	writeJSON(w, PersonSetupLink{CustomerPerson: next.Customers[len(next.Customers)-1].person(m.now()), SetupLink: m.setupLinkURL(token)})
}
