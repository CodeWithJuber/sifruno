//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"sifruno/internal/operator"
)

// The customers commands do what the panel's Customers page does, over the
// same routes (internal/operator/customer_admin.go): the panel checks every
// value and does every change. Not here: adding a person to a customer, and
// making a customer a reseller.

const customersUse = "usage: panelctl customers list|add|edit|websites|link|off|on|delete; run panelctl help"

// setupLinkForm is a setup link as the panel makes it: with the panel's
// public address in front, or without when the panel was not told one.
var setupLinkForm = regexp.MustCompile(`^(https?://[^\s/#]+)?/setup#[A-Za-z0-9_-]{43}$`)

// customerRow is a login of the Customers page. OwnerOff says that the
// customer it belongs to is turned off, which keeps a person out as well.
type customerRow struct {
	operator.CustomerLogin
	OwnerOff bool
}

func runCustomers(args []string, state, base string, out, errs io.Writer) error {
	if len(args) == 0 {
		return errors.New(customersUse)
	}
	sub := args[0]
	f := flag.NewFlagSet("customers "+sub, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	var username, name, email, website, add, remove, confirm string
	var asJSON bool
	if sub != "list" {
		f.StringVar(&username, "username", "", "")
	}
	switch sub {
	case "list":
		f.BoolVar(&asJSON, "json", false, "")
	case "add":
		f.StringVar(&website, "website", "", "")
		f.StringVar(&name, "name", "", "")
		f.StringVar(&email, "email", "", "")
		f.BoolVar(&asJSON, "json", false, "")
	case "edit":
		f.StringVar(&name, "name", "", "")
		f.StringVar(&email, "email", "", "")
	case "websites":
		f.StringVar(&add, "add", "", "")
		f.StringVar(&remove, "remove", "", "")
	case "link":
		f.StringVar(&confirm, "confirm", "", "")
		f.BoolVar(&asJSON, "json", false, "")
	case "delete":
		f.StringVar(&confirm, "confirm", "", "")
	case "off", "on":
	default:
		return errors.New(customersUse)
	}
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return fmt.Errorf("customers %s was given an option or word it does not take. Nothing was done. Run panelctl help for its options.", sub)
	}
	given := map[string]bool{}
	f.Visit(func(set *flag.Flag) { given[set.Name] = true })
	switch {
	case sub == "list":
	case username == "":
		return fmt.Errorf("%s requires --username with a customer's username", sub)
	case sub == "add" && website == "":
		return errors.New("add requires --website with the domain of a website the customer may manage, or several with commas between them")
	case sub == "edit" && !given["name"] && !given["email"]:
		return errors.New("edit requires --name, --email or both; an empty one, --name '', clears it")
	case sub == "websites" && add == "" && remove == "":
		return errors.New("websites requires --add or --remove with a website's domain, or several with commas between them")
	}
	c, done, err := openPanel(state, base, "")
	if err != nil {
		return err
	}
	defer done()
	if sub == "add" {
		return c.addCustomer(username, name, email, domainList(website), asJSON, out)
	}
	raw, logins, err := c.logins()
	if err != nil {
		return err
	}
	if sub == "list" {
		if asJSON {
			return printJSON(out, raw)
		}
		return c.listCustomers(logins, out, errs)
	}
	i := slices.IndexFunc(logins, func(l customerRow) bool { return l.Username == username })
	if i < 0 {
		return fmt.Errorf("No customer has the username %s. Nothing was done. Run panelctl customers list and give a username exactly as it is shown.", c.plain(username))
	}
	login := logins[i]
	switch sub {
	case "edit":
		if !given["name"] {
			name = login.Name
		}
		if !given["email"] {
			email = login.Email
		}
		return c.editCustomer(login, name, email, out)
	case "websites":
		return c.changeWebsites(login, domainList(add), domainList(remove), out)
	case "link":
		return c.newLink(login, confirm, asJSON, out)
	case "delete":
		return c.deleteCustomer(login, confirm, out)
	}
	return c.turn(login, sub == "off", logins, out)
}

// domainList is the domains of an option, without what is empty between two
// commas.
func domainList(text string) []string {
	var domains []string
	for _, domain := range strings.Split(text, ",") {
		if domain = strings.TrimSpace(domain); domain != "" && !slices.Contains(domains, domain) {
			domains = append(domains, domain)
		}
	}
	return domains
}

// customerCall changes or makes the login that username names; what is the
// change, for when no answer arrives.
func (c *websitesClient) customerCall(username, action, what string, body, into any) error {
	path := "/api/v1/session/customers"
	if action != "" {
		path += "/" + url.PathEscape(username) + "/" + action
	}
	err := c.call(context.Background(), websiteReadWait, http.MethodPost, path, body, into)
	if err != nil {
		return unanswered(err, what+" Look with panelctl customers list before you ask again.")
	}
	return nil
}

// logins are every login the Customers page shows: the customers in the
// panel's order, each followed by the people it added.
func (c *websitesClient) logins() (json.RawMessage, []customerRow, error) {
	var raw json.RawMessage
	if err := c.call(context.Background(), websiteReadWait, http.MethodGet, "/api/v1/session/customers", nil, &raw); err != nil {
		return nil, nil, err
	}
	var list operator.CustomerLoginList
	if json.Unmarshal(raw, &list) != nil || list.Items == nil {
		return nil, nil, errors.New("The panel's list of customers could not be read. Check that panelctl is of the same release as the panel.")
	}
	var logins []customerRow
	for _, customer := range list.Items {
		logins = append(logins, customerRow{CustomerLogin: customer})
		for _, p := range customer.People {
			person := operator.CustomerLogin{Username: p.Username, Name: p.Name, Disabled: p.Disabled, Setup: p.Setup,
				SetupExpiresAt: p.SetupExpiresAt, CreatedAt: p.CreatedAt, Of: customer.Username}
			logins = append(logins, customerRow{person, customer.Disabled})
		}
	}
	return raw, logins, nil
}

func (c *websitesClient) listCustomers(logins []customerRow, out, errs io.Writer) error {
	if len(logins) == 0 {
		_, err := fmt.Fprintln(out, "There are no customers. Add one with panelctl customers add.")
		return err
	}
	_, sites, err := c.sites()
	if err != nil {
		fmt.Fprintf(errs, "The list of websites could not be read, so only their number is shown: %v\n", err)
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "USERNAME\tSIGN-IN\tNAME\tEMAIL\tBELONGS TO\tWEBSITES")
	for _, l := range logins {
		owner, websites := "-", fmt.Sprint(len(l.Websites))
		switch {
		case l.Of != "":
			owner, websites = "customer "+l.Of, "the customer's"
		case l.Under != "":
			owner = "reseller " + l.Under
		case l.Reseller != nil:
			owner = "is a reseller"
		}
		if err == nil && l.Of == "" {
			websites = c.domainsOf(l.Websites, sites)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.plain(l.Username), signIn(l), dash(c.plain(l.Name)), dash(c.plain(l.Email)), c.plain(owner), websites)
	}
	return w.Flush()
}

func dash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

// signIn says whether a login can sign in.
func signIn(l customerRow) string {
	switch {
	case l.Disabled:
		return "turned off"
	case l.OwnerOff:
		return "its customer is turned off"
	case l.Setup == "done":
		return "works"
	case l.Setup == "pending" && l.SetupExpiresAt != nil:
		return "waits for setup until " + utcMinute(*l.SetupExpiresAt)
	case l.Setup == "expired":
		return "setup link too old"
	}
	return "not set up"
}

func utcMinute(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

// domainsOf names websites by their domains, and counts those this server
// does not have any more.
func (c *websitesClient) domainsOf(ids []string, sites []websiteRow) string {
	var names []string
	gone := 0
	for _, id := range ids {
		if i := slices.IndexFunc(sites, func(s websiteRow) bool { return s.AccountID == id }); i >= 0 {
			names = append(names, c.plain(sites[i].Domain))
		} else {
			gone++
		}
	}
	slices.Sort(names)
	if gone > 0 {
		names = append(names, fmt.Sprintf("%d deleted", gone))
	}
	return dash(strings.Join(names, ", "))
}

// websiteIDs are the account IDs of the websites with these domains.
func (c *websitesClient) websiteIDs(domains []string, sites []websiteRow) ([]string, error) {
	ids := []string{}
	for _, domain := range domains {
		site, err := c.pick(sites, domain)
		if err != nil {
			return nil, err
		}
		ids = append(ids, site.AccountID)
	}
	return ids, nil
}

func (c *websitesClient) addCustomer(username, name, email string, domains []string, asJSON bool, out io.Writer) error {
	_, sites, err := c.sites()
	if err != nil {
		return err
	}
	ids, err := c.websiteIDs(domains, sites)
	if err != nil {
		return err
	}
	var made operator.CustomerSetupLink
	body := map[string]any{"username": username, "name": name, "email": email, "websites": ids}
	if err = c.customerCall(username, "", "The login may or may not have been made; if it was, panelctl customers link makes a link for it.", body, &made); err != nil {
		return err
	}
	return c.printLink(made, asJSON, fmt.Sprintf("The login %s was made. It opens %s.", c.plain(made.Username), c.domainsOf(made.Websites, sites)), out)
}

// newLink replaces a login's setup link. One that signs in already loses its
// password, so its username is asked for twice.
func (c *websitesClient) newLink(login customerRow, confirm string, asJSON bool, out io.Writer) error {
	name := c.plain(login.Username)
	if login.Setup == "done" && confirm != login.Username {
		return fmt.Errorf("%s has a password and signs in with it. A new setup link takes away its password, authenticator app and passkeys and signs it out everywhere, until it is set up again. Nothing was done. Give --confirm with the username again to do it.", name)
	}
	var made operator.CustomerSetupLink
	if err := c.customerCall(login.Username, "setup-link", "The link may or may not have been made. If it was, the old link or password no longer works.", map[string]any{}, &made); err != nil {
		return err
	}
	said := fmt.Sprintf("%s has a new setup link. A link made before it no longer works.", name)
	if login.Setup == "done" {
		said = fmt.Sprintf("The sign-in of %s was reset: its old password, authenticator app and passkeys no longer work, and it is signed out everywhere.", name)
	}
	if login.Disabled {
		said += fmt.Sprintf(" The login is still turned off, and the link opens only once it is on: panelctl customers on --username %s.", name)
	}
	said += c.ownerOff(login)
	return c.printLink(made, asJSON, said, out)
}

// printLink shows a setup link, the only time it can be seen: the panel keeps
// its hash.
func (c *websitesClient) printLink(made operator.CustomerSetupLink, asJSON bool, said string, out io.Writer) error {
	if !setupLinkForm.MatchString(made.SetupLink) || made.SetupExpiresAt == nil {
		return errors.New("The panel's answer holds no setup link that can be read, though the login was probably changed. Check that panelctl is of the same release as the panel, then make a new link with panelctl customers link.")
	}
	if asJSON {
		return printJSON(out, made)
	}
	where := ""
	if strings.HasPrefix(made.SetupLink, "/") {
		where = "Put the address your customers open the panel at in front of it, such as https://panel.example.com:2083: this panel was not told its own.\n"
	}
	_, err := fmt.Fprintf(out, "%s\n\nSend this link to them in a private message; whoever opens it first gets the login:\n  %s\n%s\nThey choose a password there and connect an authenticator app. The link works once, until %s. It is shown only here; panelctl customers link makes a new one.\n",
		said, made.SetupLink, where, utcMinute(*made.SetupExpiresAt))
	return err
}

func (c *websitesClient) editCustomer(login customerRow, name, email string, out io.Writer) error {
	// The list does not say a person's email, so an edit could lose it.
	if login.Of != "" {
		return fmt.Errorf("%s is a person whom the customer %s added, not a customer. Nothing was done. edit changes a customer's own name and email.", c.plain(login.Username), c.plain(login.Of))
	}
	var now operator.CustomerLogin
	if err := c.customerCall(login.Username, "profile", "The name and email may or may not have been saved.", map[string]any{"name": name, "email": email}, &now); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "%s is now kept as: name %s, email %s.\n", c.plain(now.Username), dash(c.plain(now.Name)), dash(c.plain(now.Email)))
	return err
}

// changeWebsites sends the login's whole list, as the route takes it: what it
// has now, without one set of websites and with another.
func (c *websitesClient) changeWebsites(login customerRow, add, remove []string, out io.Writer) error {
	name := c.plain(login.Username)
	if login.Of != "" {
		return fmt.Errorf("%s is a person whom the customer %s added, and opens that customer's websites. Nothing was done. Run the command with --username %s.", name, c.plain(login.Of), c.plain(login.Of))
	}
	_, sites, err := c.sites()
	if err != nil {
		return err
	}
	given, err := c.websiteIDs(add, sites)
	if err != nil {
		return err
	}
	taken, err := c.websiteIDs(remove, sites)
	if err != nil {
		return err
	}
	for i, id := range taken {
		switch {
		case slices.Contains(given, id):
			return fmt.Errorf("%s is both in --add and in --remove. Nothing was done.", c.plain(remove[i]))
		case !slices.Contains(login.Websites, id):
			return fmt.Errorf("%s does not have the website %s. Nothing was done. panelctl customers list shows what it has.", name, c.plain(remove[i]))
		}
	}
	next := slices.DeleteFunc(slices.Clone(login.Websites), func(id string) bool { return slices.Contains(taken, id) })
	for _, id := range given {
		if !slices.Contains(next, id) {
			next = append(next, id)
		}
	}
	if len(taken) == 0 && len(next) == len(login.Websites) {
		_, err = fmt.Fprintf(out, "%s has that already. Nothing was changed.\n", name)
		return err
	}
	var now operator.CustomerLogin
	if err = c.customerCall(login.Username, "websites", "The websites may or may not have been changed.", map[string]any{"websites": next}, &now); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s now opens %s.\n", name, c.domainsOf(now.Websites, sites))
	return err
}

// ownerOff says what still keeps a person out whose own login is on.
func (c *websitesClient) ownerOff(login customerRow) string {
	if !login.OwnerOff {
		return ""
	}
	owner := c.plain(login.Of)
	return fmt.Sprintf(" The customer %s, whom it belongs to, is turned off: until that one is on, this login cannot sign in and its setup link does not open. panelctl customers on --username %s turns it on.", owner, owner)
}

func (c *websitesClient) turn(login customerRow, off bool, logins []customerRow, out io.Writer) error {
	name := c.plain(login.Username)
	if login.Disabled == off {
		state := "on"
		if off {
			state = "off"
		}
		_, err := fmt.Fprintf(out, "The login %s is %s already. Nothing was changed.%s\n", name, state, c.ownerOff(login))
		return err
	}
	var now operator.CustomerLogin
	if err := c.customerCall(login.Username, "state", "The login may or may not have been changed.", map[string]any{"disabled": off}, &now); err != nil {
		return err
	}
	if now.Disabled != off {
		return fmt.Errorf("The panel's answer does not say that %s was changed. Look at it with panelctl customers list.", name)
	}
	if !off {
		_, err := fmt.Fprintf(out, "The login %s is on again.%s\n", name, c.ownerOff(login))
		return err
	}
	people := ""
	if len(login.People) > 0 {
		people = ", and so were the people it added"
	}
	fmt.Fprintf(out, "The login %s is off: it cannot sign in and was signed out everywhere%s. Its websites go on. Undo it with panelctl customers on --username %s.\n", name, people, name)
	// A reseller and its customers are turned off one by one.
	var customers []string
	for _, l := range logins {
		if l.Under == login.Username {
			customers = append(customers, c.plain(l.Username))
		}
		if l.Username == login.Under && !l.Disabled {
			fmt.Fprintf(out, "Its reseller, %s, can turn it on again too.\n", c.plain(l.Username))
		}
	}
	if len(customers) > 0 {
		fmt.Fprintf(out, "%s is a reseller. The logins of its customers are not changed: %s.\n", name, strings.Join(customers, ", "))
	}
	return nil
}

func (c *websitesClient) deleteCustomer(login customerRow, confirm string, out io.Writer) error {
	name := c.plain(login.Username)
	var people []string
	for _, p := range login.People {
		people = append(people, c.plain(p.Username))
	}
	with := ""
	if len(people) > 0 {
		with = ", with those of the people it added: " + strings.Join(people, ", ")
	}
	if confirm != login.Username {
		return fmt.Errorf("Deleting a customer removes the login %s%s. It cannot be undone; the websites stay on this server. Nothing was done. Give --confirm with the username again to do it.", name, with)
	}
	var gone operator.CustomerLogin
	if err := c.customerCall(login.Username, "delete", "The login may or may not have been removed.", map[string]any{}, &gone); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "The login %s was removed%s. Its websites stay on this server.\n", name, with)
	return err
}
