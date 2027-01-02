package operator

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Customer logins. A customer (a site owner) signs in like an admin, with a
// username, a password and an authenticator code, and reaches only the
// websites (hosting accounts) an admin gave it. The admin never sees or
// sets the customer's password: the customer chooses it, and connects an
// authenticator app, through a one-time setup link the admin sends
// (customer_setup.go).
//
// customers.json sits next to admins.json and is kept the same way: 0600,
// bounded, written atomically, every field checked on read. A customer and
// an admin never share a username, so one sign-in form serves both.
//
// What a customer session may do is decided in two places: the operator
// package says who the session acts for (Principal), and the API's route
// table (internal/api/customer_routes.go) says which routes that may use.

const (
	customersFile     = "customers.json"
	maxCustomersBytes = 16 << 20 // 500 customers with 10 passkeys each (about 1 KiB per passkey as authenticators make them)
	maxCustomers      = 500
	// maxCustomerSites bounds one customer's websites, and with them the
	// request that sets them.
	maxCustomerSites = 64
	// setupLinkLifetime: a link is a credential sent over mail or chat, so it
	// works for a day only (Jev, 0.75). The admin can make a new one.
	setupLinkLifetime = 24 * time.Hour
	// maxCustomerName and maxCustomerEmail bound the admin's record of who
	// a customer is, in characters (Unicode code points).
	maxCustomerName  = 100
	maxCustomerEmail = 254
)

var accountIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

// setupLink is the stored half of a setup link: the SHA-256 of its 256-bit
// secret, never the secret. The secret is random, so a plain hash is enough.
type setupLink struct {
	Hash      string    `json:"hash"`
	ExpiresAt time.Time `json:"expires_at"`
}

// valid reports whether a stored link holds a SHA-256 and an end.
func (l setupLink) valid() bool {
	hash, err := base64.RawStdEncoding.Strict().DecodeString(l.Hash)
	return err == nil && len(hash) == sha256.Size && !l.ExpiresAt.IsZero()
}

// customerRecord: Password and TOTP are set together once setup is done;
// until then Setup holds the link. Exactly one of the two is present.
//
// Name and Email are the admin's record of who the customer is: a person or
// a business, and an address to reach them. Both are optional. Sign-in, setup
// and access never read them, and the customer's own session is never given
// them. The panel writes to the address only when an admin has it email a
// setup link, or turned on the emails to customers: about a website
// (WebsiteOwners), or the link for a forgotten password (password_reset.go),
// where the address is one of two proofs and never enough by itself. They
// are left out of the file while empty, so a file with no name or email set
// is the one an earlier panel wrote and reads.
type customerRecord struct {
	Username  string        `json:"username"`
	Name      string        `json:"name,omitempty"`
	Email     string        `json:"email,omitempty"`
	Websites  []string      `json:"websites"`
	Password  *passwordHash `json:"password,omitempty"`
	TOTP      *adminTOTP    `json:"totp,omitempty"`
	Setup     *setupLink    `json:"setup,omitempty"`
	Disabled  bool          `json:"disabled"`
	CreatedAt time.Time     `json:"created_at"`
	// Token is the ID (never the token) of the API token that made the
	// login for a website (website_login.go): only that token adds more
	// websites to it, and the website's sign-in link may give it a new
	// setup link until setup is done. Empty for a login an admin made; it
	// is left out of the file then, so such a file is one an earlier panel
	// reads.
	Token string `json:"token,omitempty"`
	// Of is set for a person a customer added (customer_people.go): the
	// username of that customer's own login, whose websites the person
	// reaches. It has none of its own then. Left out of the file otherwise,
	// for the same reason.
	Of string `json:"of,omitempty"`
	// Reseller lets a customer's own login add customers of its own
	// and says how many, and which websites it may make
	// (customer_resellers.go). Under is set for such a customer: the username
	// of its reseller, who has every website it has. Nobody has both, and a
	// person has neither. Left out of the file otherwise, for the same
	// reason.
	Reseller *ResellerGrant `json:"reseller,omitempty"`
	Under    string         `json:"under,omitempty"`
	// Passkeys come after setup; a new setup link removes them.
	loginPasskeys
}

type customerFile struct {
	Version   int              `json:"version"`
	Customers []customerRecord `json:"customers"`
}

// ready reports whether the customer can sign in: set up and not disabled.
// For a person a customer added that is half the answer: canSignIn has the
// whole one.
func (c customerRecord) ready() bool { return c.Password != nil && c.TOTP != nil && !c.Disabled }

// owner is the login whose websites c reaches: its own, or for a person a
// customer added, that customer's. Nothing else says what a login reaches.
func (f *customerFile) owner(c customerRecord) (customerRecord, bool) {
	if c.Of == "" {
		return c, true
	}
	i, found := f.find(c.Of)
	if !found {
		return customerRecord{}, false
	}
	return f.Customers[i], true
}

// turnedOn reports whether nobody turned the login off, nor, for a person a
// customer added, that customer's own login.
func (f *customerFile) turnedOn(c customerRecord) bool {
	owner, found := f.owner(c)
	return found && !c.Disabled && !owner.Disabled
}

// canSignIn reports whether the login is set up and turned on.
func (f *customerFile) canSignIn(c customerRecord) bool { return c.ready() && f.turnedOn(c) }

func (f *customerFile) find(username string) (int, bool) {
	if f == nil {
		return -1, false
	}
	for i, c := range f.Customers {
		if c.Username == username {
			return i, true
		}
	}
	return -1, false
}

// clone copies every record deeply. The manager publishes customer files as
// read-only snapshots (Manager.customers), so a change is always made on a
// clone and then stored whole.
func (f *customerFile) clone() customerFile {
	out := customerFile{Version: 1, Customers: make([]customerRecord, len(f.Customers))}
	for i, c := range f.Customers {
		c.Websites = slices.Clone(c.Websites)
		if c.Password != nil {
			p := *c.Password
			c.Password = &p
		}
		if c.TOTP != nil {
			t := *c.TOTP
			c.TOTP = &t
		}
		if c.Setup != nil {
			s := *c.Setup
			c.Setup = &s
		}
		if c.Reseller != nil {
			c.Reseller = c.Reseller.clone()
		}
		c.loginPasskeys = c.loginPasskeys.clone()
		out.Customers[i] = c
	}
	return out
}

// normalWebsites checks a list of hosting account IDs and returns it sorted
// and without repeats; ok is false for a malformed ID or too many.
func normalWebsites(ids []string) ([]string, bool) {
	if len(ids) > maxCustomerSites {
		return nil, false
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !accountIDPattern.MatchString(id) {
			return nil, false
		}
		out = append(out, id)
	}
	slices.Sort(out)
	return slices.Compact(out), true
}

// normalName trims a customer's name and reports whether it can be kept: at
// most 100 characters, on one line, with no control characters. Empty means
// no name.
func normalName(s string) (string, bool) {
	s = strings.TrimSpace(s)
	return s, utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxCustomerName && !strings.ContainsFunc(s, unicode.IsControl)
}

// normalEmail trims a contact address and reports whether it is one address
// of the form local@domain: at most 254 characters, one @ with text on each
// side, and no spaces or control characters. It is kept as typed otherwise;
// whether it receives mail is the admin's to know. Empty means no address.
func normalEmail(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	local, domain, found := strings.Cut(s, "@")
	switch {
	case !found || local == "" || domain == "" || strings.Contains(domain, "@"):
		return s, false
	case !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxCustomerEmail:
		return s, false
	}
	return s, !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func (f customerFile) validate(admins adminFile) error {
	if f.Version != 1 || len(f.Customers) > maxCustomers {
		return errors.New("unsupported customer file")
	}
	// Passkey IDs and user handles are unique across admins and customers.
	seen, passkeys := map[string]bool{}, map[string]bool{}
	for _, a := range admins.Admins {
		if a.loginPasskeys.validate(passkeys) != nil {
			return errors.New("invalid admin record")
		}
	}
	for _, c := range f.Customers {
		websites, ok := normalWebsites(c.Websites)
		_, isAdmin := admins.find(c.Username)
		if !validUsername(c.Username) || seen[c.Username] || isAdmin || c.CreatedAt.IsZero() || !ok || !slices.Equal(websites, c.Websites) {
			return errors.New("invalid customer record")
		}
		// A name and an email are stored as a change leaves them: trimmed
		// and within their rules.
		name, nameOK := normalName(c.Name)
		email, emailOK := normalEmail(c.Email)
		if !nameOK || !emailOK || name != c.Name || email != c.Email || c.Token != "" && !validManagementID(c.Token) {
			return errors.New("invalid customer record")
		}
		switch {
		case c.Password != nil && c.TOTP != nil && c.Setup == nil:
			_, _, hashOK := c.Password.decode()
			_, secretOK := decodeTOTPSecret(c.TOTP.Secret)
			if !hashOK || !secretOK || c.TOTP.LastStep < 0 {
				return errors.New("invalid customer record")
			}
		case c.Password == nil && c.TOTP == nil && c.Setup != nil:
			if !c.Setup.valid() || c.PasskeyUser != "" || len(c.Passkeys) > 0 {
				return errors.New("invalid customer record")
			}
		default:
			return errors.New("invalid customer record")
		}
		if c.loginPasskeys.validate(passkeys) != nil || c.Of != "" && !f.validPerson(c) || !f.validReseller(c) {
			return errors.New("invalid customer record")
		}
		seen[c.Username] = true
	}
	return nil
}

// loadCustomers reads customers.json with the checks admins.json gets. A
// missing file means no customer exists yet.
func loadCustomers(dir string, admins adminFile) (customerFile, error) {
	var out customerFile
	found, err := readPrivateJSON(dir, customersFile, maxCustomersBytes, &out)
	if err != nil {
		return customerFile{}, err
	}
	if !found {
		return customerFile{Version: 1, Customers: []customerRecord{}}, nil
	}
	for i := range out.Customers {
		if out.Customers[i].Websites == nil {
			out.Customers[i].Websites = []string{}
		}
	}
	if err := out.validate(admins); err != nil {
		return customerFile{}, err
	}
	return out, nil
}

// saveCustomers replaces customers.json atomically, after the same checks a
// read makes. Called with adminMu held.
func saveCustomers(dir string, file customerFile, admins adminFile) error {
	if err := file.validate(admins); err != nil {
		return err
	}
	return writePrivateJSON(dir, customersFile, maxCustomersBytes, file)
}
