package operator

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"time"
)

// An admin's routes for customer logins, under /api/v1/session/customers:
// list, create (with a setup link), add a person, change websites, change the name and
// email, turn off and on, make a new setup link (which also resets the
// password and authenticator), make it a reseller, and remove. Each needs an
// admin's own session (managementAuthorization), not a token, a customer, or
// an admin viewing as a customer.
//
// A reseller has most of them for its own customers, under
// /api/v1/session/my-customers (customer_resellers.go). The handlers are the
// same ones: a gate admits the request and says who asks (customerAsker), and
// customerTargetLocked finds a login only when it is one of the asker's.

// customerBodyBytes bounds a request that lists websites or carries a name
// and an email: 64 IDs of 32 characters, quoted, with a 100-character name
// and a 254-character email sent as UTF-8, fit with room to spare.
const customerBodyBytes = 4096

// WebsiteCheck answers which of the given hosting account IDs do not exist.
// The API sets it (CheckWebsitesWith) so an admin gives a customer real
// websites only; without it an ID is checked for its form only. An ID that
// does not exist gives nothing: hosting account IDs are 128 random bits and
// never reused.
type WebsiteCheck func(ctx context.Context, ids []string) (missing []string, err error)

// CheckWebsitesWith sets the check for the websites an admin gives a
// customer.
func (m *Manager) CheckWebsitesWith(check WebsiteCheck) { m.websiteCheck.Store(&check) }

// SetPublicAddress sets the address customers reach the panel at, such as
// https://panel.example.com:2083; setup links start with it. Without it a
// link is a path, and the panel puts the admin's own address in front.
func (m *Manager) SetPublicAddress(address string) { m.publicAddress.Store(&address) }

// CustomerLogin is what the panel shows an admin about a customer's login:
// never its password hash, authenticator secret or setup link. Name and
// Email are the admin's record of who the customer is; each is "" when not
// set.
type CustomerLogin struct {
	Username string   `json:"username"`
	Name     string   `json:"name"`
	Email    string   `json:"email"`
	Websites []string `json:"websites"`
	Disabled bool     `json:"disabled"`
	// Setup is "done", "pending" (the link works) or "expired".
	Setup          string     `json:"setup"`
	SetupExpiresAt *time.Time `json:"setup_expires_at"`
	CreatedAt      time.Time  `json:"created_at"`
	// People are who else signs in for this customer (customer_people.go),
	// by username. Of is set when this login is such a person: the username
	// of the customer it belongs to.
	People []CustomerPerson `json:"people"`
	Of     string           `json:"of"`
	// Reseller is set when the login may have customers of its own, and
	// Under when it is such a customer: the username of its reseller.
	Reseller *ResellerGrant `json:"reseller"`
	Under    string         `json:"under"`
}

type CustomerLoginList struct {
	Items    []CustomerLogin `json:"items"`
	Capacity int             `json:"capacity"`
}

// CustomerSetupLink answers a new login or a new setup link. It is the only
// place the link appears; the server keeps only its hash.
type CustomerSetupLink struct {
	CustomerLogin
	SetupLink string `json:"setup_link"`
}

func (f *customerFile) public(c customerRecord, now time.Time) CustomerLogin {
	p := c.person(now)
	out := CustomerLogin{Username: c.Username, Name: c.Name, Email: c.Email, Websites: slices.Clone(c.Websites), Disabled: c.Disabled,
		Setup: p.Setup, SetupExpiresAt: p.SetupExpiresAt, CreatedAt: c.CreatedAt, People: f.people(c.Username, now), Of: c.Of, Under: c.Under}
	if c.Reseller != nil {
		out.Reseller = c.Reseller.clone()
	}
	return out
}

// newSetupLink makes a link's secret and the half the server keeps.
func (m *Manager) newSetupLink() (string, setupLink, error) {
	token, err := randomToken()
	if err != nil {
		return "", setupLink{}, err
	}
	sum := sha256.Sum256([]byte(token))
	expires := m.now().UTC().Truncate(time.Second).Add(setupLinkLifetime)
	return token, setupLink{Hash: base64.RawStdEncoding.EncodeToString(sum[:]), ExpiresAt: expires}, nil
}

// setupLinkURL puts the secret in the fragment, which browsers do not send
// to the server or in a Referer.
func (m *Manager) setupLinkURL(token string) string {
	base := ""
	if p := m.publicAddress.Load(); p != nil {
		base = *p
	}
	return base + "/setup#" + token
}

// What the routes that give a login its websites answer.
const (
	noWebsiteChosen = "Choose at least one website for this login."
	unknownWebsite  = "One of the chosen websites is not on this server any more. Reload the page and choose again."
)

// checkWebsites answers the request and returns false when the websites are
// malformed, too many or none, or cannot be checked; otherwise it returns
// them, and those of them that are not on this server.
func (m *Manager) checkWebsites(w http.ResponseWriter, r *http.Request, ids []string) (websites, missing []string, ok bool) {
	websites, ok = normalWebsites(ids)
	switch {
	case !ok:
		WriteError(w, 422, "invalid_websites", "Choose at most 64 websites from the panel's list.")
		return nil, nil, false
	case len(websites) == 0:
		WriteError(w, 422, "invalid_websites", noWebsiteChosen)
		return nil, nil, false
	}
	check := m.websiteCheck.Load()
	if check == nil || *check == nil {
		return websites, nil, true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	missing, err := (*check)(ctx, websites)
	if err != nil {
		WriteError(w, 503, "operator_unavailable", "The Panel helper did not answer, so the panel could not check the websites. Nothing changed. Try again in a minute.")
		return nil, nil, false
	}
	return websites, missing, true
}

// checkProfile answers the request and returns false when the name or the
// email cannot be kept; otherwise it returns both trimmed. Its answers never
// repeat what was sent.
func checkProfile(w http.ResponseWriter, name, email string) (string, string, bool) {
	name, ok := normalName(name)
	if !ok {
		WriteError(w, 422, "invalid_name", "Use at most 100 characters for the name, on one line, without tabs or other control characters.")
		return "", "", false
	}
	email, ok = normalEmail(email)
	if !ok {
		WriteError(w, 422, "invalid_email", "Enter one email address, such as name@example.com: at most 254 characters, with no spaces. Or leave it empty.")
		return "", "", false
	}
	return name, email, true
}

// customerTarget is the customer a route's {username} names. Called with
// adminMu held; an unknown or malformed name answers 404, and so does one that
// is not the asker's, in the same words: a reseller does not learn which other
// logins there are.
func (m *Manager) customerTargetLocked(w http.ResponseWriter, r *http.Request, who customerAsker) (customerFile, int, bool) {
	username := r.PathValue("username")
	next, ok := m.customersLocked(w, who)
	if !ok {
		return customerFile{}, -1, false
	}
	i, found := next.find(username)
	if !validUsername(username) || !found || !who.has(next.Customers[i]) {
		WriteError(w, 404, "customer_not_found", "That customer is not on the list. It may have been removed. Reload the page.")
		return customerFile{}, -1, false
	}
	return next, i, true
}

// commitCustomersLocked saves a changed customer file and publishes it,
// after rechecking the admin session that asked (lock order adminMu, then
// mu). Called with adminMu held.
func (m *Manager) commitCustomersLocked(w http.ResponseWriter, id string, a activeSession, next customerFile) bool {
	if !m.stillActiveLocked(id, a) {
		WriteError(w, 401, "unauthorized", "Your session ended before the change was saved, so nothing changed. Sign in again and try again.")
		return false
	}
	if err := saveCustomers(m.dir, next, m.admins); err != nil {
		WriteError(w, 503, "operator_unavailable", "The change could not be saved on the server, so nothing changed. Check the panel's disk, then try again.")
		return false
	}
	m.customers.Store(&next)
	return true
}

// dropPendingLocked forgets a customer's half-finished setup, so an old
// link's secret cannot finish it. Called with adminMu held.
func (m *Manager) dropPendingLocked(username string) {
	for key, p := range m.customerPending {
		if p.username == username {
			delete(m.customerPending, key)
		}
	}
}

func (m *Manager) listCustomers(w http.ResponseWriter, _ *http.Request, who customerAsker) {
	now := m.now()
	customers := m.customers.Load()
	out := CustomerLoginList{Items: []CustomerLogin{}, Capacity: who.capacity}
	for _, c := range customers.Customers {
		if c.Of == "" && who.has(c) {
			out.Items = append(out.Items, customers.public(c, now))
		}
	}
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].Username < out.Items[j].Username })
	writeJSON(w, out)
}

// roomForLocked answers the request and returns false when who asks cannot add
// a login with this username. A taken one is not said to be whose. Called with
// adminMu held.
func (m *Manager) roomForLocked(w http.ResponseWriter, next *customerFile, who customerAsker, username string) bool {
	_, isAdmin := m.admins.find(username)
	_, isCustomer := next.find(username)
	switch {
	case !who.admin && next.resellerFull(who.reseller):
		WriteError(w, 409, "reseller_limit", "You have as many customers as your login may have, so nobody was added. Ask your host for more, or remove a customer who no longer needs to sign in.")
	case isAdmin || isCustomer:
		WriteError(w, 409, "username_taken", "Someone already signs in with this username. Choose another one.")
	case len(next.Customers) >= maxCustomers && who.admin:
		WriteError(w, 409, "customer_limit", "This panel already has 500 customer logins, the most it keeps. Remove one that is no longer used, then try again.")
	case len(next.Customers) >= maxCustomers:
		WriteError(w, 409, "customer_limit", "This server already has the most customer logins it keeps, so nobody was added. Ask your host to make room, then try again.")
	default:
		return true
	}
	return false
}

func (m *Manager) createCustomer(w http.ResponseWriter, r *http.Request, who customerAsker) {
	// Name and Email are optional: left out, or empty, they are not set.
	var input struct {
		Username string   `json:"username"`
		Name     string   `json:"name"`
		Email    string   `json:"email"`
		Websites []string `json:"websites"`
	}
	if !decodeJSONWithin(w, r, &input, false, customerBodyBytes) {
		return
	}
	if !validUsername(input.Username) {
		WriteError(w, 422, "invalid_username", "Choose a username of 3 to 32 lowercase letters, digits, dots, dashes or underscores, starting with a letter.")
		return
	}
	if problem := resellersUsername(input.Username); !who.admin && problem != "" {
		WriteError(w, 422, "invalid_username", problem)
		return
	}
	name, email, ok := checkProfile(w, input.Name, input.Email)
	if !ok {
		return
	}
	websites, missing, ok := m.checkWebsites(w, r, input.Websites)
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
	next, ok := m.customersLocked(w, who)
	if !ok {
		return
	}
	if !m.roomForLocked(w, &next, who, input.Username) {
		return
	}
	record := customerRecord{Username: input.Username, Name: name, Email: email, Websites: websites, Setup: &link, CreatedAt: m.now().UTC().Truncate(time.Second), Under: who.reseller}
	if !keepsWithReseller(w, &next, who, record) {
		return
	}
	if len(missing) > 0 {
		WriteError(w, 422, "unknown_website", unknownWebsite)
		return
	}
	next.Customers = append(next.Customers, record)
	if !m.commitCustomersLocked(w, who.id, who.session, next) {
		return
	}
	tellCustomerNamed(r.Context(), record.Username)
	writeJSON(w, CustomerSetupLink{CustomerLogin: next.public(record, m.now()), SetupLink: m.setupLinkURL(token)})
}

// setCustomerWebsites replaces a login's websites. One the login already had
// that is not on this server any more is dropped, not refused: a login from
// the copy of a lost server still has that server's websites, no page shows
// them, and the panel sends a login's whole list with every change. It gave
// nothing, since hosting account IDs are never reused. A customer under a
// reseller gets only what its reseller has, and a reseller keeps what its
// customers have.
func (m *Manager) setCustomerWebsites(w http.ResponseWriter, r *http.Request, who customerAsker) {
	var input struct {
		Websites []string `json:"websites"`
	}
	if !decodeJSONWithin(w, r, &input, false, customerBodyBytes) {
		return
	}
	websites, missing, ok := m.checkWebsites(w, r, input.Websites)
	if !ok {
		return
	}
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next, i, ok := m.customerTargetLocked(w, r, who)
	if !ok {
		return
	}
	if next.Customers[i].Of != "" {
		WriteError(w, 409, "customers_person", "This person reaches the websites of the customer they belong to. Change that customer's websites instead.")
		return
	}
	c := &next.Customers[i]
	before := c.Websites
	c.Websites = websites
	if !keepsWithReseller(w, &next, who, *c) {
		return
	}
	isGone := func(id string) bool { return slices.Contains(missing, id) }
	if slices.ContainsFunc(missing, func(id string) bool { return !slices.Contains(before, id) }) {
		WriteError(w, 422, "unknown_website", unknownWebsite)
		return
	}
	c.Websites = slices.DeleteFunc(websites, isGone)
	if len(c.Websites) == 0 {
		WriteError(w, 422, "invalid_websites", noWebsiteChosen)
		return
	}
	var lost []string
	if slices.ContainsFunc(before, func(id string) bool { return !slices.Contains(c.Websites, id) }) {
		lost = next.with(c.Username)
	}
	// What is gone from the server leaves a reseller's customers with it, or
	// the admin would be told to take away a website no page shows.
	for _, username := range next.customersUnder(c.Username) {
		j, _ := next.find(username)
		if under := &next.Customers[j]; slices.ContainsFunc(under.Websites, isGone) {
			under.Websites = slices.DeleteFunc(under.Websites, isGone)
			lost = append(lost, next.with(username)...)
		}
	}
	if !customersKeepWebsites(w, &next, c.Username) || !m.commitCustomersLocked(w, who.id, who.session, next) {
		return
	}
	// Their sessions meet the new list at the next request; phpMyAdmin asks
	// the panel nothing.
	for _, username := range lost {
		m.endOutside(customerLogin(username))
	}
	writeJSON(w, next.public(next.Customers[i], m.now()))
}

// setCustomerProfile changes the admin's record of who a customer is: its
// name and contact email. Both are sent, and the pair replaces the old one;
// an empty value clears it. The login, its websites and its sessions are
// not touched.
func (m *Manager) setCustomerProfile(w http.ResponseWriter, r *http.Request, who customerAsker) {
	var input struct {
		Name  *string `json:"name"`
		Email *string `json:"email"`
	}
	if !decodeJSONWithin(w, r, &input, false, customerBodyBytes) {
		return
	}
	if input.Name == nil || input.Email == nil {
		WriteError(w, 422, "invalid_request", "Send both name and email. An empty one clears it.")
		return
	}
	name, email, ok := checkProfile(w, *input.Name, *input.Email)
	if !ok {
		return
	}
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next, i, ok := m.customerTargetLocked(w, r, who)
	if !ok {
		return
	}
	next.Customers[i].Name, next.Customers[i].Email = name, email
	if !m.commitCustomersLocked(w, who.id, who.session, next) {
		return
	}
	writeJSON(w, next.public(next.Customers[i], m.now()))
}

// setCustomerState turns a login off or on. Turning it off ends the
// customer's sessions at once, and its people's, who cannot sign in while it
// is off; an admin can still view the panel as it. A reseller's customers are
// not turned off with it.
func (m *Manager) setCustomerState(w http.ResponseWriter, r *http.Request, who customerAsker) {
	var input struct {
		Disabled *bool `json:"disabled"`
	}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	if input.Disabled == nil {
		WriteError(w, 422, "invalid_request", "Send disabled: true to turn the login off, or false to turn it on.")
		return
	}
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next, i, ok := m.customerTargetLocked(w, r, who)
	if !ok {
		return
	}
	next.Customers[i].Disabled = *input.Disabled
	if !m.commitCustomersLocked(w, who.id, who.session, next) {
		return
	}
	if *input.Disabled {
		m.endLoginsLocked(next.with(next.Customers[i].Username), false)
	}
	writeJSON(w, next.public(next.Customers[i], m.now()))
}

// newCustomerSetupLink resets a login: the password, authenticator and
// passkeys are cleared, the customer's sessions end, and a new link replaces
// any old one. The people the customer added keep their logins.
// It is how a customer who lost the authenticator app gets back in.
func (m *Manager) newCustomerSetupLink(w http.ResponseWriter, r *http.Request, who customerAsker) {
	var input struct{}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	token, link, err := m.newSetupLink()
	if err != nil {
		WriteError(w, 503, "operator_unavailable", "The link could not be made right now. Nothing changed. Try again.")
		return
	}
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next, i, ok := m.customerTargetLocked(w, r, who)
	if !ok {
		return
	}
	c := &next.Customers[i]
	// The passkeys go with the password and authenticator: the new setup
	// may be for someone other than whoever held them. The token that made
	// the login goes too: from now on the admin's link sets it up, never a
	// sign-in link the token asks for (setupForSignIn).
	c.Password, c.TOTP, c.Setup, c.loginPasskeys, c.Token = nil, nil, &link, loginPasskeys{}, ""
	if !m.commitCustomersLocked(w, who.id, who.session, next) {
		return
	}
	m.endLoginsLocked([]string{c.Username}, false)
	writeJSON(w, CustomerSetupLink{CustomerLogin: next.public(*c, m.now()), SetupLink: m.setupLinkURL(token)})
}

// deleteCustomer removes a login, and with a customer's own login those of the
// people it added. Their sessions end, and admins viewing the panel as the
// customer go back to their own view. Its websites stay. A reseller stays
// while it has customers: nobody but an admin could change their logins then.
func (m *Manager) deleteCustomer(w http.ResponseWriter, r *http.Request, who customerAsker) {
	var input struct{}
	if !decodeJSON(w, r, &input, false) {
		return
	}
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next, i, ok := m.customerTargetLocked(w, r, who)
	if !ok {
		return
	}
	if n := len(next.customersUnder(next.Customers[i].Username)); n > 0 {
		WriteError(w, 409, "reseller_has_customers", fmt.Sprintf("%s is a reseller and still has %s, so nothing was removed. Remove those logins first, then this one.", next.Customers[i].Username, countCustomers(n)))
		return
	}
	removed := next.public(next.Customers[i], m.now())
	gone := next.with(removed.Username)
	next.Customers = slices.DeleteFunc(next.Customers, func(c customerRecord) bool { return slices.Contains(gone, c.Username) })
	if !m.commitCustomersLocked(w, who.id, who.session, next) {
		return
	}
	m.endLoginsLocked(gone, true)
	writeJSON(w, removed)
}

// ForgetWebsite takes a removed website off every customer's list. The API
// calls it after a delete succeeds. A failure to save leaves the ID on the
// list, which then gives nothing: IDs are never reused.
func (m *Manager) ForgetWebsite(accountID string) error {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	next := m.customers.Load().clone()
	changed := false
	for i := range next.Customers {
		if j, found := slices.BinarySearch(next.Customers[i].Websites, accountID); found {
			next.Customers[i].Websites = slices.Delete(next.Customers[i].Websites, j, j+1)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := saveCustomers(m.dir, next, m.admins); err != nil {
		return err
	}
	m.customers.Store(&next)
	return nil
}
