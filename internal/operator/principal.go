package operator

import (
	"context"
	"net/http"
	"slices"
	"time"
)

// Principal is who a request acts for. An admin's session, the access key
// and an API token have the whole panel. A customer's session, and an admin
// session viewing the panel as a customer, are restricted: they may reach
// only that customer's websites, and only the routes the API's customer
// table allows (internal/api/customer_routes.go).
type Principal struct {
	// Actor is what the root broker records as the actor of a change, and so
	// what the account history shows. "local-operator" for an admin (per-admin
	// names come with the audit log), "customer:<name>" for a customer, and
	// "admin:<name> as customer:<customer>" for an admin viewing as a
	// customer, so a change made while viewing is the admin's.
	Actor string
	// Customer is set for a restricted principal: the customer whose
	// websites it may reach. Login is the customer login that acts, or that
	// an admin views: Customer itself, or a person that customer added.
	Customer, Login string
	// Websites are the hosting account IDs Customer may reach, sorted.
	Websites []string
	// TokenID and TokenName are the ID and name (never the token) of the API
	// token that made the request; Admin is the signed-in admin's name, when
	// it has one; AccessKey says the session was opened with the access key,
	// which names nobody. Both hold while that admin views as a customer too.
	// The activity record keeps them beside Actor.
	TokenID, TokenName, Admin string
	AccessKey                 bool
	// LookToken says the token may only look (tokens.go); scope is the access
	// of whichever token it is.
	LookToken bool
	scope     string
	// Session is the handle of the admin's session that made the request, for
	// what must end with that session (AdminSessionLives). It is the one the
	// list of sessions shows, never the cookie's. It is empty for a token and
	// for a restricted principal.
	Session string
	// Makes is what an admin lets a reseller's own login make, or the one an
	// admin views (reseller_websites.go). It is empty for every other login.
	// Since is when Login was made: one that gets the same name after it was
	// removed is another login, and what was made for the first is not its.
	Makes ResellerGrant
	Since time.Time
}

// MakesWebsites reports whether the principal's login may make websites, up
// to its number. An admin viewing the panel as it sees what it sees there and
// starts none.
func (p Principal) MakesWebsites() bool { return p.Makes.Websites > 0 }

// Viewing reports whether an admin views the panel as a customer.
func (p Principal) Viewing() bool { return p.Restricted() && (p.Admin != "" || p.AccessKey) }

// TokenMay reports whether the principal is an API token whose access covers
// the request. It is for showing what a token can do; the request itself is
// still checked when it is made.
func (p Principal) TokenMay(method, path string) bool {
	return p.TokenID != "" && scopeAllows(p.scope, method, path)
}

// Restricted reports whether the principal is limited to one customer's
// websites.
func (p Principal) Restricted() bool { return p.Customer != "" }

// Owns reports whether a restricted principal may reach the website with
// this hosting account ID.
func (p Principal) Owns(accountID string) bool {
	_, found := slices.BinarySearch(p.Websites, accountID)
	return p.Restricted() && found
}

// SignedInAs names the login whose session made the request: the customer
// login, or the admin's own while it views as a customer. "access-key" is a
// session opened with the access key, and "" an API token.
func (p Principal) SignedInAs() string {
	switch {
	case p.TokenID != "":
		return ""
	case p.AccessKey:
		return "access-key"
	case p.Admin != "":
		return adminLogin(p.Admin)
	default:
		return customerLogin(p.Login)
	}
}

func adminLogin(username string) string    { return "admin:" + username }
func customerLogin(username string) string { return "customer:" + username }

type signedInKey struct{}

// WithSignedIn has told called when a request signs somebody in, however it
// does (a password, a passkey, a link, the access key), with who that is. It
// is for the record of sign-ins: such a request carries no session of its own
// to ask about. told gets no credential, is called with a lock held, so it must
// be quick and must not call the manager, and is not called when the sign-in
// is refused.
func WithSignedIn(ctx context.Context, told func(Principal)) context.Context {
	return context.WithValue(ctx, signedInKey{}, told)
}

type customerNamedKey struct{}

// WithCustomerNamed has told called when a request made a customer's login or
// started to view the panel as one, with that customer's username: the two
// changes of this package whose address does not name it. It is for the record of changes.
// told may be called with a lock held, so it must be quick and must not call
// the manager, and is not called when the request is refused.
func WithCustomerNamed(ctx context.Context, told func(username string)) context.Context {
	return context.WithValue(ctx, customerNamedKey{}, told)
}

func tellCustomerNamed(ctx context.Context, username string) {
	if told, _ := ctx.Value(customerNamedKey{}).(func(string)); told != nil {
		told(username)
	}
}

// StillReaches reports whether the login behind an admitted request can still
// sign in, and a customer's still has the website. It is for what outlives the
// request: asked after that is made, it leaves no moment in which a login that
// is being ended (SetLoginEnded) can make one more.
func (m *Manager) StillReaches(p Principal, accountID string) bool {
	if p.TokenID != "" || p.AccessKey {
		return true
	}
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	if p.Admin != "" {
		return m.canSignInLocked(p.Admin, false)
	}
	if !m.canSignInLocked(p.Login, true) {
		return false
	}
	logins := m.customers.Load()
	i, _ := logins.find(p.Login)
	owner, found := logins.owner(logins.Customers[i])
	return found && slices.Contains(owner.Websites, accountID)
}

// AdminSessionLives reports whether the session with this handle
// (Principal.Session) is still signed in and still an admin's own: not ended,
// timed out or lost with its admin, and not viewing the panel as a customer.
// Asking is not a use of the session, so it does not keep it from timing out.
func (m *Manager) AdminSessionLives(handle string) bool {
	if !validManagementID(handle) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked()
	for _, a := range m.active {
		if a.managementID == handle {
			return !a.customer && a.viewAs == ""
		}
	}
	return false
}

// SetLoginEnded sets what is called when a login loses what it has open: it
// was reset, turned off or removed, lost a website or has a new password. It
// gets the login as Principal.SignedInAs names it, after the change is saved
// and its sessions have ended. It is called with a lock held, so it must be
// quick and must not call the manager.
func (m *Manager) SetLoginEnded(ended func(login string)) { m.loginEnded.Store(&ended) }

func (m *Manager) endOutside(login string) {
	if ended := m.loginEnded.Load(); ended != nil {
		(*ended)(login)
	}
}

// principalFor resolves a session against the current customer snapshot.
// ok is false when a customer's session has no usable login any more
// (removed, disabled or reset), or an admin views a customer that was
// removed; such a session must not act. It takes no lock: the snapshot is
// read-only.
func (m *Manager) principalFor(a activeSession) (Principal, bool) {
	customers := m.customers.Load()
	switch {
	case a.customer:
		i, found := customers.find(a.username)
		if !found || !customers.canSignIn(customers.Customers[i]) {
			return Principal{}, false
		}
		owner, _ := customers.owner(customers.Customers[i])
		return Principal{Actor: "customer:" + a.username, Customer: owner.Username, Login: a.username, Websites: slices.Clone(owner.Websites), Makes: customers.Customers[i].makes(), Since: customers.Customers[i].CreatedAt}, true
	case a.viewAs != "":
		i, found := customers.find(a.viewAs)
		if !found {
			return Principal{}, false
		}
		admin := a.username
		if admin == "" {
			admin = "local-operator"
		}
		return Principal{Actor: "admin:" + admin + " as customer:" + a.viewAs, Customer: a.viewAs, Login: a.viewAs, Websites: slices.Clone(customers.Customers[i].Websites), Admin: a.username, AccessKey: a.username == "", Makes: customers.Customers[i].makes(), Since: customers.Customers[i].CreatedAt}, true
	default:
		return Principal{Actor: "local-operator", Admin: a.username, AccessKey: a.username == "", Session: a.managementID}, true
	}
}

// sessionPrincipal is principalFor for a request, answering the request
// when the session cannot act. A customer session without a login is
// ended; an admin viewing a removed customer goes back to its own view.
func (m *Manager) sessionPrincipal(w http.ResponseWriter, id string, a activeSession) (Principal, bool) {
	p, ok := m.principalFor(a)
	if ok {
		return p, true
	}
	m.mu.Lock()
	current, live := m.active[id]
	if live && current == a {
		if a.customer {
			delete(m.active, id)
		} else {
			current.viewAs = ""
			m.active[id] = current
		}
		m.saveSoon()
	}
	m.mu.Unlock()
	if a.customer {
		WriteError(w, 401, "login_disabled", "Your panel login was turned off or removed, so you were signed out. Ask your host to turn it on again or to send you a new setup link.")
	} else {
		WriteError(w, 409, "view_as_ended", "The customer you were viewing was removed, so the panel went back to your admin view and did nothing. Reload the page.")
	}
	return Principal{}, false
}

// Scope reads the session cookie a request carries, without answering the
// request or checking Origin and CSRF (Authorize does that). restricted is
// true for a customer's session and an admin viewing as a customer; then
// ok is false when that session can no longer act and the request must be
// refused. A request without a live session is not restricted.
//
// The API calls this for every request, so a customer session meets the
// customer table also on routes that loopback serves without a session.
func (m *Manager) Scope(r *http.Request) (p Principal, restricted, ok bool) {
	_, _, a, found := m.session(r)
	if !found || (!a.customer && a.viewAs == "") {
		return Principal{}, false, true
	}
	p, ok = m.principalFor(a)
	return p, true, ok
}

// routeLists are the routes the panel shows a restricted session's controls
// for: a customer's, and those with what a login that makes websites may use.
type routeLists struct{ customer, maker []string }

// SetCustomerRoutes gives the manager the API routes a restricted session
// may use, as the API's customer table names them (method and pattern), and
// those that only a login which makes websites may use. A
// restricted session's answers carry the list, so the panel shows only what
// the session can use. It is a list for showing: the API decides every
// request on its own. Until it is set, answers carry no list.
func (m *Manager) SetCustomerRoutes(routes, makers []string) {
	lists := routeLists{customer: slices.Clone(routes), maker: slices.Concat(routes, makers)}
	slices.Sort(lists.customer)
	slices.Sort(lists.maker)
	m.customerRoutes.Store(&lists)
}

// publicSession is a session as the session routes answer it; a restricted
// session also names the routes it may use. The list is shared read-only.
func (m *Manager) publicSession(a activeSession, csrf string) Session {
	s := a.public(csrf)
	routes := m.customerRoutes.Load()
	if routes != nil && (a.customer || a.viewAs != "") {
		s.Routes = routes.customer
	}
	login := a.viewAs
	if a.customer {
		login = a.username
	}
	customers := m.customers.Load()
	if i, found := customers.find(login); found {
		s.Person = a.customer && customers.Customers[i].Of != ""
		s.Reseller = customers.Customers[i].Reseller != nil
		if routes != nil && customers.Customers[i].makes().Websites > 0 {
			s.Routes = routes.maker
		}
	}
	return s
}

// customerSessionRoomLocked makes room for one more session of this
// customer: it ends the customer's oldest session when it has four, and
// reports false when customers already hold their share of the table.
// Called with mu held.
func (m *Manager) customerSessionRoomLocked(username string) bool {
	total, oldestID := 0, ""
	var mine []string
	for id, a := range m.active {
		if !a.customer {
			continue
		}
		total++
		if a.username == username {
			mine = append(mine, id)
			if oldestID == "" || a.created.Before(m.active[oldestID].created) || (a.created.Equal(m.active[oldestID].created) && a.managementID < m.active[oldestID].managementID) {
				oldestID = id
			}
		}
	}
	if len(mine) >= maxSessionsPerCustomer {
		delete(m.active, oldestID)
		total--
	}
	return total < maxCustomerSessions
}

// endCustomerSessionsLocked ends every session of a customer and takes every
// admin session viewing it back to the admin's own view. Called with mu held
// (after adminMu, when a customer's login changes).
func (m *Manager) endCustomerSessionsLocked(username string, viewers bool) {
	for id, a := range m.active {
		switch {
		case a.customer && a.username == username:
			delete(m.active, id)
		case viewers && !a.customer && a.viewAs == username:
			a.viewAs = ""
			m.active[id] = a
		}
	}
	m.saveSoon()
}
