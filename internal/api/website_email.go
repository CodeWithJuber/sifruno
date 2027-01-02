package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
)

// A website's email, on the Email page: the mail domain this server keeps in
// Stalwart for the website's own domain, through the root broker's email
// operations (internal/hostaccounts/email.go). The routes sit under
// /api/v1/websites/, so the wizard's admission applies: a session, and for a
// POST also Origin and CSRF. An API token is refused (tokenRefusedEmail), as
// on the DNS routes. customer_routes.go says which are a customer's too:
// turning email on and off and the allowance are the admin's; the mailboxes,
// the forwarders, the catch-all and the DNS records are also the website's
// customer's. Bringing mailboxes from an old server is website_email_move.go; a
// mailbox's automatic reply and spam setting are website_email_settings.go.
//
// A mailbox's password comes in a request body of at most 4 KiB, goes to the
// broker and is kept nowhere: no answer, error, log line or activity entry
// holds it (TestWebsiteEmailKeepsPasswordsOut).
//
// Each answer says, for every DNS record the domain's mail needs, whether
// the zone this server hosts for the website holds it, and what writing it
// would leave there (emailDNSPlan). The page shows that before anything is
// written, and the write names the zone serial the page showed.

// emailService is the broker client's email side (email_client.go).
type emailService interface {
	Email(ctx context.Context, id string) (hostaccounts.EmailDomain, error)
	EnableEmail(ctx context.Context, id string, in hostaccounts.EnableEmailInput, actor string) (hostaccounts.EmailDomain, error)
	SetEmailAllowance(ctx context.Context, id string, in hostaccounts.EmailAllowanceInput, actor string) (hostaccounts.EmailDomain, error)
	DisableEmail(ctx context.Context, id string, in hostaccounts.DisableEmailInput, actor string) (hostaccounts.EmailDomain, error)
	CreateMailbox(ctx context.Context, id string, in hostaccounts.CreateMailboxInput, actor string) (hostaccounts.EmailDomain, error)
	SetMailboxPassword(ctx context.Context, id string, in hostaccounts.MailboxPasswordInput, actor string) (hostaccounts.EmailDomain, error)
	SetMailboxQuota(ctx context.Context, id string, in hostaccounts.MailboxQuotaInput, actor string) (hostaccounts.EmailDomain, error)
	DeleteMailbox(ctx context.Context, id string, in hostaccounts.DeleteMailboxInput, actor string) (hostaccounts.EmailDomain, error)
	SetForwarder(ctx context.Context, id string, in hostaccounts.ForwarderInput, actor string) (hostaccounts.EmailDomain, error)
	DeleteForwarder(ctx context.Context, id string, in hostaccounts.DeleteForwarderInput, actor string) (hostaccounts.EmailDomain, error)
	SetCatchAll(ctx context.Context, id string, in hostaccounts.CatchAllInput, actor string) (hostaccounts.EmailDomain, error)
	// client_mailsettings.go.
	MailboxSettings(ctx context.Context, id, name string) (hostaccounts.MailboxSettings, error)
	SetReply(ctx context.Context, id string, in hostaccounts.ReplyInput, actor string) (hostaccounts.MailboxSettings, error)
	SetSpam(ctx context.Context, id string, in hostaccounts.SpamInput, actor string) (hostaccounts.MailboxSettings, error)
}

// WebsiteEmail is the website's email as the Email page reads it.
type WebsiteEmail struct {
	AccountID     string                        `json:"account_id"`
	Revision      uint64                        `json:"revision" doc:"The website's revision, for expected_revision."`
	Live          bool                          `json:"live" doc:"The website is active. While it is not, mailboxes and DNS records cannot change."`
	Available     bool                          `json:"available" doc:"This server hosts email (installed with install.sh --email)."`
	Domain        string                        `json:"domain"`
	Hosted        bool                          `json:"hosted" doc:"Email is on for the website's domain."`
	MailHost      string                        `json:"mail_host,omitempty" doc:"The name mail programs connect to and the MX record names."`
	WebmailURL    string                        `json:"webmail_url,omitempty" doc:"Where webmail is, for the website's mailboxes: https://mail_host/. Left out when webmail does not run here, the website's email is not hosted here, or a website on this server has the mail host's name."`
	AllowanceMB   uint32                        `json:"allowance_mb,omitempty" doc:"What the mailboxes' sizes may add up to, in MiB."`
	Mailboxes     []hostaccounts.Mailbox        `json:"mailboxes" doc:"named_by stands with a mailbox that another website's forwarder on this server leads to: when it is deleted, that mail is lost and the name cannot become a forwarder. Only the admin's own session is told which websites: domains, at most ten, and more, the number of the others. reply stands with a mailbox that replies automatically, now or from the day from on, until the day until; each is left out for none."`
	Forwarders    []hostaccounts.Forwarder      `json:"forwarders" doc:"The addresses that pass their mail on, each with the 1 to 10 addresses it goes to. lost names those of them whose domain's email is on this server and that do not exist there: mail to them is lost."`
	CatchAll      string                        `json:"catch_all,omitempty" doc:"The address that gets the mail for addresses that do not exist; left out when that mail is refused."`
	Missing       []hostaccounts.MissingAddress `json:"missing,omitempty" doc:"Addresses of the domain that forwarders on this server name and that do not exist here, at most 100. Mail to them is lost while the domain's email is on this server. Also said while it is not. named_by, the websites whose forwarders they are, is for the admin's own session only."`
	MissingMore   int                           `json:"missing_more,omitempty" doc:"How many more such addresses there are than missing has."`
	Version       string                        `json:"version,omitempty" doc:"What the mailboxes' names, the forwarders and the catch-all are now, for expected_version."`
	ForwardersOff bool                          `json:"forwarders_off,omitempty" doc:"The mail server was set up by a release without forwarders, so there are none and none can be made until install.sh has run again."`
	SettingsOff   bool                          `json:"settings_off,omitempty" doc:"The mail server was set up by a release without automatic replies and spam settings, so a mailbox has none until install.sh has run again."`
	RepliesUnread bool                          `json:"replies_unread,omitempty" doc:"Which mailboxes reply automatically could not be read just now."`
	Records       []WebsiteEmailRecord          `json:"records" doc:"The DNS records the domain's mail needs."`
	DNS           WebsiteEmailDNS               `json:"dns"`
	Recent        []hostaccounts.EmailEvent     `json:"recent" doc:"The website's newest email changes, oldest first. For a customer, actor is you, customer (another login of this website) or host."`
	Written       []WebsiteEmailWritten         `json:"written,omitempty" doc:"After the DNS action: the record sets it wrote."`
}

// WebsiteEmailDNS says where the website's DNS is, as far as writing the
// records goes.
type WebsiteEmailDNS struct {
	State  string `json:"state" enum:"hosted,elsewhere,unread" doc:"hosted: this server hosts the zone. elsewhere: it does not. unread: it could not be read."`
	Serial uint32 `json:"serial,omitempty" doc:"The zone's serial, for expected_serial."`
}

// WebsiteEmailRecord is one record the domain's mail needs, and how the
// zone on this server stands to it.
type WebsiteEmailRecord struct {
	Name    string   `json:"name" doc:"The name relative to the domain: @ for the domain itself."`
	Type    string   `json:"type" enum:"MX,TXT"`
	Value   string   `json:"value"`
	State   string   `json:"state" enum:"ok,missing,different,unknown" doc:"unknown: this server does not host the zone, or could not read it, or the record is kept elsewhere (blocked says so)."`
	Current []string `json:"current,omitempty" doc:"What the zone holds in its place, when different."`
	After   []string `json:"after,omitempty" doc:"What the DNS action writes in the place of current, or adds when there is no current; other values of the set stay. Left out when it writes nothing here."`
	Blocked string   `json:"blocked,omitempty" doc:"Why the DNS action leaves this record as it is, when it is not ok."`
}

// WebsiteEmailWritten names one record set the DNS action wrote.
type WebsiteEmailWritten struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type websiteEmailOutput struct{ Body WebsiteEmail }

// webmailURL is where webmail is for a website's mailboxes, or "" when there
// is none to show. Webmail runs at the mail server's own name, and the web
// server gives that name to no website: a website with it would take webmail's
// page. So the link is shown only while no website on this server has the
// name, as its domain or an alias, with or without its www. form. A list that
// fails hides the link rather than guess. Only the answer is looked at, so
// no one is told which website it is.
func webmailURL(ctx context.Context, o Options, e hostaccounts.EmailDomain) string {
	host := strings.ToLower(strings.TrimSpace(o.MailHost))
	// Webmail shows the mail server's own name; one that Stalwart does not
	// use (yet) would name another server than the rest of the page.
	if !o.Webmail || host == "" || !e.Hosted || e.MailHost != host || o.Accounts == nil || panelHost(o.PanelHosts, host) {
		return ""
	}
	accounts, err := o.Accounts.List(ctx)
	if err != nil {
		return ""
	}
	for _, a := range accounts {
		if sameHost(a, host) {
			return ""
		}
	}
	return "https://" + host + "/"
}

// The request bodies. Huma echoes nothing of them: prepareEmailJSON refuses
// whatever it could not decode.
type WebsiteEmailAllowanceBody struct {
	ExpectedRevision uint64 `json:"expected_revision" doc:"The revision the website had when the page loaded."`
	AllowanceMB      uint32 `json:"allowance_mb" doc:"What the mailboxes' sizes may add up to, in MiB."`
}

type WebsiteEmailDisableBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Domain           string `json:"domain" doc:"The website's domain, typed by the person."`
}

type WebsiteMailboxBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Name             string `json:"name" doc:"The part before the @."`
	Password         string `json:"password"`
	QuotaMB          uint32 `json:"quota_mb" doc:"The mailbox's size in MiB."`
}

type WebsiteMailboxPasswordBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Name             string `json:"name"`
	Password         string `json:"password"`
}

type WebsiteMailboxQuotaBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Name             string `json:"name"`
	QuotaMB          uint32 `json:"quota_mb"`
}

type WebsiteMailboxDeleteBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedVersion  string `json:"expected_version" doc:"The version the page showed. 409 when the mailboxes, forwarders or catch-all changed since."`
	Name             string `json:"name"`
}

type WebsiteForwarderBody struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	Name             string   `json:"name" doc:"The part before the @."`
	To               []string `json:"to" doc:"The whole addresses its mail goes to, 1 to 10. One on a domain whose email is on this server must be a mailbox there."`
}

type WebsiteForwarderChangeBody struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	ExpectedVersion  string   `json:"expected_version" doc:"The version the page showed. 409 when the mailboxes, forwarders or catch-all changed since."`
	Name             string   `json:"name" doc:"The part before the @."`
	To               []string `json:"to" doc:"The whole addresses its mail goes to from now on, 1 to 10. One on a domain whose email is on this server must be a mailbox there."`
}

type WebsiteForwarderDeleteBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedVersion  string `json:"expected_version" doc:"The version the page showed. 409 when the mailboxes, forwarders or catch-all changed since."`
	Name             string `json:"name"`
}

type WebsiteCatchAllBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedVersion  string `json:"expected_version" doc:"The version the page showed. 409 when the mailboxes, forwarders or catch-all changed since."`
	Name             string `json:"name" doc:"The part before the @ of one of the website's mailboxes; empty turns the catch-all off."`
}

type WebsiteEmailDNSBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedSerial   uint32 `json:"expected_serial" doc:"The zone serial the page showed."`
}

type websiteEmailInput[B any] struct {
	AccountID string `path:"account_id"`
	Body      B
}

const (
	emailRoute = "/api/v1/websites/sites/{account_id}/email"

	emailNotSetUp      = "This panel cannot manage email yet, so none is shown. Whoever runs this server can add that by updating Sifruno."
	emailOff           = "This server does not host email, so nothing was changed. Whoever runs this server can turn that on."
	emailNotLive       = "This website is suspended or not set up yet, so its email cannot change. Whoever runs this server can resume it."
	emailNotHosted     = "Email is not on for this website, so nothing was changed. Reload the page to see it as it is now. Whoever runs this server can turn email on."
	emailDomainTaken   = "The mail server already has this domain, or another website uses that name, so email was not turned on. Check the other websites' domains on this server."
	emailMailboxTaken  = "A mailbox with this name already exists, so nothing was made. Choose another name, or use that mailbox."
	emailWebmailData   = "Webmail on this server could not remove what an earlier mailbox of this name left there, such as its contacts, so no mailbox was made. Try again in a minute. If it keeps failing, whoever runs this server can check it."
	emailWebmailStep   = "journalctl -u sifruno-broker says when it failed; run install.sh again if webmail's files are missing"
	emailNoMailbox     = "There is no mailbox with this name, so nothing was changed. It may have been deleted. Reload the page to see the mailboxes as they are now."
	emailMailboxLimit  = "This website has the most mailboxes it may have (100), so nothing was made. Delete one you no longer need, then try again."
	emailNameForwards  = "A forwarder with this name already exists, so nothing was made. Choose another name, or change or delete that forwarder."
	emailNoForwarder   = "There is no forwarder with this name, so nothing was changed. It may have been deleted. Reload the page to see the forwarders as they are now."
	emailForwarderMax  = "This website has the most forwarders it may have (50), so nothing was made. Delete one you no longer need, then try again."
	emailForwarderIn   = "A forwarder on this server already passes mail on to this address, and one forwarder cannot lead to another, so nothing was made. Make a mailbox with this name, or choose another name."
	emailChanged       = "This website's mailboxes, forwarders or catch-all changed after you opened the page, so nothing was changed now. Reload the page to see them as they are, then try again."
	emailForwardersOff = "The mail server on this server was set up before Sifruno had forwarders, so nothing was changed. Whoever runs this server can add them by updating Sifruno."
	emailOverNew       = "With this size the mailboxes would add up to more than the website's email allowance, so nothing was made. Choose a smaller size, make another mailbox smaller, or ask whoever runs this server for a larger allowance."
	emailOverSize      = "With this size the mailboxes would add up to more than the website's email allowance, so the size was not changed. Choose a smaller size, make another mailbox smaller, or ask whoever runs this server for a larger allowance."
	emailOverAllowance = "The mailboxes' sizes add up to more than this allowance, so it was not changed. Make mailboxes smaller or delete one first, or choose a larger allowance."
	emailWeakPassword  = "The mail server refused this password as easy to guess, so nothing was changed. Use a longer password that is not a common word, or generate one."
	emailStale         = "The website or its email changed, or the server was busy with another change, so nothing was changed. Reload the page, then try again."
	emailGone          = "The server no longer has this website's hosting account, so nothing was changed. Reload the page."
	emailDomainTyped   = "The domain typed is not this website's domain, so nothing was deleted. Type it exactly as shown, then try again."
	emailBadEnable     = "The server refused the allowance, so email was not turned on. Choose from 50 MB to 1 TB."
	emailBadAllowance  = "The server refused the allowance, so it was not changed. Choose from 50 MB to 1 TB."
	emailBadMailbox    = "The server refused the mailbox as written, so nothing was made. A name holds lowercase letters, digits, dots, hyphens and underscores, starting and ending with a letter or digit; a password has 8 to 128 characters and does not begin with $ or {; a size is 50 MB to 50 GB."
	emailBadPassword   = "The server refused the password, so it was not changed. A password has 8 to 128 characters that can be typed, and does not begin with $ or {."
	emailBadSize       = "The server refused the size, so it was not changed. A mailbox's size is 50 MB to 50 GB."
	emailBadForwarder  = "The server refused the forwarder as written, so nothing was saved. A name holds lowercase letters, digits, dots, hyphens and underscores, starting and ending with a letter or digit. It passes mail to 1 to 10 whole addresses, such as name@example.com, written without accents, and never to itself."
	emailRefused       = "The server refused the request as it was sent, so nothing was changed. Reload the page, then try again. If it happens again, the panel and the server may be different versions."
	emailNoAnswer      = "The mail server did not answer, so this website's email is not shown. Try again in a minute. If it keeps failing, whoever runs this server can check it."
	// As with DNS, no answer or a failed one may follow a change that was made.
	emailNotConfirmed = "The mail server did not confirm the change, so the panel cannot tell whether it was made. Reload the page to see the email as it is now before you try again."
	emailStillOn      = "Another change to this website's email is still running, so nothing was changed. Wait for its answer, then try again."
	emailTooMany      = "This website's email was changed many times in the last few minutes, so nothing was changed now. Wait a few minutes, then try again."

	emailDNSElsewhere = "This server does not host this website's DNS zone, so no record was written. Copy the records from the page to the company that hosts the domain's DNS."
	emailDNSUnread    = "The DNS server did not answer, so no record was written. Try again in a minute. If it keeps failing, whoever runs this server can check it."

	emailBlockedKept    = "Your host keeps this name, so it is left as it is."
	emailBlockedKeptAd  = "A customer may not change this name. Whoever runs this server can write it."
	emailDMARCElsewhere = "A CNAME record stands at this name, so another service keeps the domain's DMARC policy. Leave it as it is; that service shows the policy."
	emailBlockedCNAME   = "A CNAME record stands at this name, and nothing else may share it. Remove the CNAME record on the website's Domains and SSL page first."
	emailBlockedTwoSPF  = "The domain has more than one SPF record, so mail servers trust none of them. Keep one of them on the website's Domains and SSL page first."
	emailBlockedFullSPF = "The SPF record there asks for as many DNS lookups as mail servers allow (10), so adding this server would break it for all of the domain's mail. Remove a sender it no longer needs on the website's Domains and SSL page first."
	emailBlockedLongSPF = "The SPF record would become too long. Shorten the one there on the website's Domains and SSL page first."
)

// What a refused address of a forwarder means; %s is the address, as the
// person wrote it, or without one "One of the addresses". The first is also
// for another website's forwarder, and does not say that there is one.
const (
	emailForwardTo          = "A forwarder on this server leads to a mailbox here or to an address outside. %s is no mailbox here, so nothing was saved. Check its spelling, or enter another address."
	emailForwardToForwarder = "%s is a forwarder itself, and one forwarder cannot lead to another, so nothing was saved. Enter the addresses that it goes to."
	emailForwardRefused     = "The mail server does not take %s, so nothing was saved. Look for a typing error, first of all after the last dot, such as .con for .com."
	emailOneAddress         = "one of the addresses"
)

// forwardRefusal is the text with the address the refusal was for.
func forwardRefusal(text string, err error) string {
	address := emailOneAddress
	var refused *hostaccounts.ForwardAddressError
	if errors.As(err, &refused) && refused.Address != "" {
		address = refused.Address
	}
	if before, _, _ := strings.Cut(text, "%s"); address == emailOneAddress && (before == "" || strings.HasSuffix(before, ". ")) {
		address = "O" + address[1:]
	}
	return fmt.Sprintf(text, address)
}

// forwarderNamedRefusal is emailForwarderIn for the admin: with the websites
// whose forwarders they are.
func forwarderNamedRefusal(by hostaccounts.NamedBy) string {
	names := slices.Clone(by.Domains)
	switch {
	case by.More == 1:
		names = append(names, "1 more website")
	case by.More > 1:
		names = append(names, strconv.Itoa(by.More)+" more websites")
	}
	which := "A forwarder of " + names[0] + " already passes"
	if last := len(names) - 1; last > 0 {
		which = "Forwarders of " + strings.Join(names[:last], ", ") + " and " + names[last] + " already pass"
	}
	return which + strings.TrimPrefix(emailForwarderIn, "A forwarder on this server already passes")
}

// What an admin can do about it, under Technical details.
const (
	emailOffStep        = "to host email here, run install.sh again on the server, as root, with --email --mail-host NAME"
	emailForwardersStep = "to add forwarders, run install.sh again on the server, as root, with the options it was installed with, --email and --mail-host NAME among them; mailboxes and their mail stay"
	emailNoAnswerStep   = "if it happens again, check the stalwart and sifruno-broker services on the server"
)

var emailNotSetUpNote = errors.New("account service: no email operations; update Sifruno, then restart the Panel helper (sifruno-broker)")

var emailMutationPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/email/(enable|allowance|disable|mailboxes|mailboxes/password|mailboxes/quota|mailboxes/delete|mailboxes/reply|mailboxes/spam|forwarders|forwarders/change|forwarders/delete|catch-all|dns|move/look|move/file|move/mailboxes|move/copy|move/stop|move/finish)$`)

// allowedEmailMutation is one of the email POSTs.
func allowedEmailMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && emailMutationPath.MatchString(r.URL.Path)
}

// tokenRefusedEmail is true on a website's email routes, which an API token
// may neither read nor change.
func tokenRefusedEmail(p string) bool {
	rest, ok := strings.CutPrefix(p, "/api/v1/websites/sites/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	return len(parts) >= 2 && parts[1] == "email"
}

// prepareEmailJSON bounds and checks an email change's body before Huma
// decodes it: only the change's own keys, each of its kind, and numbers that
// fit, so that no refusal of Huma's can quote the body, which may hold a
// password.
func prepareEmailJSON(w http.ResponseWriter, r *http.Request) bool {
	text := func(name string) wizardField { return wizardField{name: name} }
	whole := func(name string) wizardField { return wizardField{name: name, whole: true} }
	fields, limit := []wizardField{whole("expected_revision")}, int64(4096)
	switch m := emailMutationPath.FindStringSubmatch(r.URL.Path); m[1] {
	case "enable", "allowance":
		fields = append(fields, whole("allowance_mb"))
	case "disable":
		fields = append(fields, text("domain"))
	case "mailboxes":
		fields = append(fields, text("name"), text("password"), whole("quota_mb"))
	case "mailboxes/password":
		fields = append(fields, text("name"), text("password"))
	case "mailboxes/quota":
		fields = append(fields, text("name"), whole("quota_mb"))
	case "forwarders":
		fields = append(fields, text("name"), wizardField{name: "to", texts: true})
	case "forwarders/change":
		fields = append(fields, text("expected_version"), text("name"), wizardField{name: "to", texts: true})
	case "mailboxes/delete", "forwarders/delete", "catch-all":
		fields = append(fields, text("expected_version"), text("name"))
	case "mailboxes/reply":
		fields, limit = append(fields, text("expected_version"), text("name"), wizardField{name: "on", flag: true}, text("subject"), text("text"), text("first_day"), text("last_day")), maxMailboxReplyBody
	case "mailboxes/spam":
		fields, limit = append(fields, text("expected_version"), text("name"), text("folder"), wizardField{name: "never", texts: true}, wizardField{name: "always", texts: true}), maxMailboxSpamBody
	case "dns":
		fields = append(fields, whole("expected_serial"))
	case "move/look":
		fields = append(fields, text("migration"))
	case "move/file":
		// The backup file's bytes, which its handler reads as a stream.
		return true
	case "move/mailboxes":
		return prepareEmailMoveJSON(w, r)
	case "move/copy":
		// The names of 100 mailboxes.
		fields, limit = append(fields, text("migration"), wizardField{name: "mailboxes", texts: true}), 16<<10
	case "move/finish":
		fields, limit = append(fields, wizardField{name: "names", texts: true}), 16<<10
	case "move/stop":
		// Stop waits for no page to be read again.
		fields = nil
	}
	if !prepareStrictJSONWithin(w, r, fields, limit) {
		return false
	}
	raw, err := io.ReadAll(r.Body)
	var body map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &body) != nil {
		operator.WriteError(w, 400, "invalid_request", "The request must be one JSON object.")
		return false
	}
	for _, f := range fields {
		value, given := body[f.name]
		if !f.whole || !given {
			continue
		}
		bits := 32
		if f.name == "expected_revision" {
			bits = 64
		}
		if _, err := strconv.ParseUint(string(value), 10, bits); err != nil {
			operator.WriteError(w, 422, "invalid_request", f.name+" must be a whole number of at most "+strconv.Itoa(bits)+" bits.")
			return false
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return true
}

// ---- The DNS records ------------------------------------------------------

// emailDefaultTTL is a new record set's time to live.
const emailDefaultTTL = 3600

// spfTerms are the terms of an SPF record (RFC 7208), and false for a text
// that is none.
func spfTerms(value string) ([]string, bool) {
	terms := strings.Fields(value)
	if len(terms) == 0 || !strings.EqualFold(terms[0], "v=spf1") {
		return nil, false
	}
	return terms[1:], true
}

// spfMechanism is a term without its qualifier, and its qualifier.
func spfMechanism(term string) (string, byte) {
	if term != "" && strings.IndexByte("+-~?", term[0]) >= 0 {
		return strings.ToLower(term[1:]), term[0]
	}
	return strings.ToLower(term), '+'
}

// spfAll is where a record's "all" term is, or its length: no receiver reads
// a mechanism after it.
func spfAll(terms []string) int {
	if i := slices.IndexFunc(terms, func(t string) bool { m, _ := spfMechanism(t); return m == "all" }); i >= 0 {
		return i
	}
	return len(terms)
}

// maxSPFLookups is how many of an SPF record's terms may ask DNS: past it a
// receiver takes the whole record as broken (RFC 7208, 4.6.4).
const maxSPFLookups = 10

// spfLookups counts the record's own terms that ask DNS. What a record it
// includes asks counts too, but is not seen here.
func spfLookups(value string) int {
	terms, _ := spfTerms(value)
	all := spfAll(terms)
	n := 0
	for i, t := range terms {
		m, _ := spfMechanism(t)
		name := m
		if at := strings.IndexAny(m, ":/="); at >= 0 {
			name = m[:at]
		}
		switch name {
		case "include", "a", "mx", "ptr", "exists":
			if i < all {
				n++
			}
		case "redirect":
			if all == len(terms) {
				n++
			}
		}
	}
	return n
}

// spfMerge is the SPF record there with what ours allows added to it: each
// mechanism of ours that it does not pass already goes in before its "all"
// term and modifiers, so every sender it names stays allowed and it ends as
// it did. same is true when it passes them all already; a term after "all"
// passes nothing.
func spfMerge(there, ours string) (merged string, same bool) {
	terms, _ := spfTerms(there)
	need, _ := spfTerms(ours)
	var add []string
	for _, n := range need {
		name, _ := spfMechanism(n)
		if name == "all" || strings.Contains(name, "=") {
			continue
		}
		if !slices.ContainsFunc(terms[:spfAll(terms)], func(t string) bool { m, q := spfMechanism(t); return m == name && q == '+' }) {
			add = append(add, n)
			terms = slices.DeleteFunc(terms, func(t string) bool { m, _ := spfMechanism(t); return m == name })
		}
	}
	if len(add) == 0 {
		return there, true
	}
	at := slices.IndexFunc(terms, func(t string) bool { m, _ := spfMechanism(t); return m == "all" || strings.Contains(m, "=") })
	if at < 0 {
		at = len(terms)
	}
	return strings.Join(append([]string{"v=spf1"}, slices.Insert(terms, at, add...)...), " "), false
}

func isDMARC(value string) bool {
	tag, _, _ := strings.Cut(value, ";")
	return strings.EqualFold(strings.Join(strings.Fields(tag), ""), "v=DMARC1")
}

// sameMX is whether an MX value names the host ours does, whatever its
// priority.
func sameMX(there, ours string) bool {
	a, b := strings.Fields(there), strings.Fields(ours)
	return len(a) == 2 && len(b) == 2 && strings.EqualFold(strings.TrimSuffix(a[1], "."), strings.TrimSuffix(b[1], "."))
}

// emailDNSSet is one record set the DNS action writes.
type emailDNSSet struct {
	name, typ string
	ttl       uint32
	values    []string
}

// emailDNSPlan compares each record the mail needs with the zone, and says
// what writing it would leave: MX at its name is replaced; the SPF record at
// the domain is merged into (spfMerge), and every other TXT value there
// stays; a DKIM key's set becomes the key; _dmarc is written only where no
// DMARC record stands, nor a CNAME that hands it to another service. Records come back in the order given; the sets to
// write are ordered so that MX, which moves the mail, goes last.
func emailDNSPlan(records []hostaccounts.DNSRecordSet, zone []hostaccounts.DNSRecordSet) ([]WebsiteEmailRecord, []emailDNSSet) {
	find := func(name, typ string) *hostaccounts.DNSRecordSet {
		for i := range zone {
			if strings.EqualFold(zone[i].Name, name) && zone[i].Type == typ {
				return &zone[i]
			}
		}
		return nil
	}
	out := make([]WebsiteEmailRecord, len(records))
	var sets, last []emailDNSSet
	for i, want := range records {
		value := want.Values[0]
		record := WebsiteEmailRecord{Name: want.Name, Type: want.Type, Value: value, State: "missing"}
		there := find(want.Name, want.Type)
		var values []string
		ttl := uint32(emailDefaultTTL)
		if there != nil {
			values, ttl = there.Values, there.TTL
		}
		// after is what the page shows as new; whole is the set as written.
		var after, whole []string
		_, spf := spfTerms(value)
		switch {
		case isDMARC(value) && find(want.Name, "CNAME") != nil:
			record.State, record.Current, record.Blocked = "unknown", slices.Clone(find(want.Name, "CNAME").Values), emailDMARCElsewhere
		case find(want.Name, "CNAME") != nil:
			record.State, record.Current, record.Blocked = "different", slices.Clone(find(want.Name, "CNAME").Values), emailBlockedCNAME
		case want.Type == "MX":
			switch {
			case len(values) == 1 && sameMX(values[0], value):
				record.State = "ok"
			default:
				if len(values) > 0 {
					record.State, record.Current = "different", slices.Clone(values)
				}
				after, whole = []string{value}, []string{value}
			}
		case spf:
			var found, rest []string
			for _, v := range values {
				if _, ok := spfTerms(v); ok {
					found = append(found, v)
				} else {
					rest = append(rest, v)
				}
			}
			switch len(found) {
			case 0:
				after, whole = []string{value}, append(rest, value)
			case 1:
				merged, same := spfMerge(found[0], value)
				switch {
				case same:
					record.State = "ok"
				case spfLookups(merged) > maxSPFLookups:
					record.State, record.Current, record.Blocked = "different", found, emailBlockedFullSPF
				case len(merged) > 4000:
					record.State, record.Current, record.Blocked = "different", found, emailBlockedLongSPF
				default:
					record.State, record.Current = "different", found
					after, whole = []string{merged}, slices.Clone(values)
					whole[slices.Index(whole, found[0])] = merged
				}
			default:
				record.State, record.Current, record.Blocked = "different", found, emailBlockedTwoSPF
			}
		case isDMARC(value):
			if slices.ContainsFunc(values, isDMARC) {
				record.State = "ok"
			} else {
				after, whole = []string{value}, append(slices.Clone(values), value)
			}
		default:
			if len(values) == 1 && values[0] == value {
				record.State = "ok"
			} else {
				if len(values) > 0 {
					record.State, record.Current = "different", slices.Clone(values)
				}
				after, whole = []string{value}, []string{value}
			}
		}
		record.After = after
		out[i] = record
		if whole != nil {
			set := emailDNSSet{want.Name, want.Type, ttl, whole}
			if want.Type == "MX" {
				last = append(last, set)
			} else {
				sets = append(sets, set)
			}
		}
	}
	return out, append(sets, last...)
}

// emailKept leaves out of the plan what a customer may not change, by the
// broker's own rule (hostaccounts.DNSKept), saying why on its record.
func emailKept(records []WebsiteEmailRecord, sets []emailDNSSet, zone []hostaccounts.DNSRecordSet, domain string, keep hostaccounts.DNSKeep, why string) []emailDNSSet {
	return slices.DeleteFunc(sets, func(s emailDNSSet) bool {
		if hostaccounts.DNSKept(zone, domain, keep, hostaccounts.DNSRecordSet{Name: s.name, Type: s.typ, TTL: s.ttl, Values: s.values}) == "" {
			return false
		}
		for i := range records {
			if records[i].Name == s.name && records[i].Type == s.typ && records[i].After != nil {
				records[i].After, records[i].Blocked = nil, why
			}
		}
		return true
	})
}

// emailSetName is a record set as a sentence names it.
func emailSetName(domain string, s emailDNSSet) string {
	if s.name == "@" {
		return s.typ + " of " + domain
	}
	return s.typ + " of " + s.name + "." + domain
}

// dnsWriteFailed says at which set a write of several stopped, why, and
// what to do; then which sets were written before it and which were not
// tried. The page shows 900 characters of it, so the lists come last and
// each names no more than has room. what is one of them, as "email record".
func dnsWriteFailed(err error, what, domain string, written, rest []emailDNSSet) error {
	names := func(sets []emailDNSSet) string {
		const room = 240
		out := emailSetName(domain, sets[0])
		for i, s := range sets[1:] {
			name := ", " + emailSetName(domain, s)
			if len(out)+len(name) > room {
				return out + " and " + strconv.Itoa(len(sets)-1-i) + " more"
			}
			out += name
		}
		return out
	}
	why, status := "the DNS server did not confirm it, so the panel cannot tell whether it was written", http.StatusServiceUnavailable
	switch {
	case errors.Is(err, hostaccounts.ErrDNSNameKept):
		why, status = "your host keeps that name", http.StatusConflict
	case errors.Is(err, hostaccounts.ErrDNSNameTaken):
		why, status = "a CNAME record stands at that name", http.StatusConflict
	case errors.Is(err, hostaccounts.ErrDNSZoneTaken):
		why, status = "another website on this server uses that name", http.StatusConflict
	case errors.Is(err, hostaccounts.ErrConflict), errors.Is(err, hostaccounts.ErrNotFound):
		why, status = "the DNS zone changed meanwhile", http.StatusConflict
	case errors.Is(err, hostaccounts.ErrInvalid):
		why, status = "the server refused the record", http.StatusUnprocessableEntity
	case errors.Is(err, hostaccounts.ErrDNSOff):
		why, status = "this server no longer hosts DNS", http.StatusConflict
	case errors.Is(err, hostaccounts.ErrBusy):
		why = "the server was busy with other work"
	case errors.Is(err, hostaccounts.ErrRecovery):
		why = "the hosting account has an unfinished change"
	}
	message := "No " + what + " was written."
	if len(written) > 0 {
		message = "Not every " + what + " was written."
	}
	message += " Stopped at " + emailSetName(domain, rest[0]) + ": " + why + ". Reload the page to see the records as they are now, then try again."
	if len(written) > 0 {
		message += " Written: " + names(written) + "."
	}
	if len(rest) > 1 {
		message += " Not tried: " + names(rest[1:]) + "."
	}
	return huma.NewError(status, message, errors.New(err.Error()))
}

// websiteEmailError says what a refused email change means. over and invalid
// are what a refused size and a refused input mean for the route. Anything
// else, no answer first of all, may have come after the change was made.
func websiteEmailError(err error, over, invalid string) error {
	technical := errors.New(err.Error())
	var said huma.StatusError
	switch {
	case errors.As(err, &said):
		return err // the panel's own refusal, in its words already
	case errors.Is(err, hostaccounts.ErrEmailOff):
		return huma.Error409Conflict(emailOff, errors.New(err.Error()+"; "+emailOffStep))
	case errors.Is(err, hostaccounts.ErrEmailNotHosted):
		return huma.Error409Conflict(emailNotHosted, technical)
	case errors.Is(err, hostaccounts.ErrEmailDomainTaken):
		return huma.Error409Conflict(emailDomainTaken, technical)
	case errors.Is(err, hostaccounts.ErrMailboxTaken):
		return huma.Error409Conflict(emailMailboxTaken, technical)
	case errors.Is(err, hostaccounts.ErrWebmailData):
		return huma.Error503ServiceUnavailable(emailWebmailData, errors.New(err.Error()+"; "+emailWebmailStep))
	case errors.Is(err, hostaccounts.ErrForwarderTaken):
		return huma.Error409Conflict(emailNameForwards, technical)
	case errors.Is(err, hostaccounts.ErrForwarderNotFound):
		return huma.Error409Conflict(emailNoForwarder, technical)
	case errors.Is(err, hostaccounts.ErrForwarderLimit):
		return huma.Error409Conflict(emailForwarderMax, technical)
	case errors.Is(err, hostaccounts.ErrForwardersOff):
		return huma.Error409Conflict(emailForwardersOff, errors.New(err.Error()+"; "+emailForwardersStep))
	case errors.Is(err, hostaccounts.ErrForwarderNamed):
		return huma.Error409Conflict(emailForwarderIn, technical)
	case errors.Is(err, hostaccounts.ErrForwardTo):
		return huma.Error422UnprocessableEntity(forwardRefusal(emailForwardTo, err), technical)
	case errors.Is(err, hostaccounts.ErrForwardToForwarder):
		return huma.Error422UnprocessableEntity(forwardRefusal(emailForwardToForwarder, err), technical)
	case errors.Is(err, hostaccounts.ErrForwardRefused):
		return huma.Error422UnprocessableEntity(forwardRefusal(emailForwardRefused, err), technical)
	case errors.Is(err, hostaccounts.ErrEmailStale):
		return huma.Error409Conflict(emailChanged, technical)
	case errors.Is(err, hostaccounts.ErrMailboxNotFound):
		return huma.Error409Conflict(emailNoMailbox, technical)
	case errors.Is(err, hostaccounts.ErrMailboxLimit):
		return huma.Error409Conflict(emailMailboxLimit, technical)
	case errors.Is(err, hostaccounts.ErrEmailAllowance) && over != "":
		return huma.Error409Conflict(over, technical)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error409Conflict(emailGone, technical)
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(emailStale, technical)
	case errors.Is(err, hostaccounts.ErrMailboxPasswordWeak):
		return huma.Error422UnprocessableEntity(emailWeakPassword, technical)
	case errors.Is(err, hostaccounts.ErrInvalid):
		return huma.Error422UnprocessableEntity(invalid, technical)
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
	default:
		return huma.Error503ServiceUnavailable(emailNotConfirmed, errors.New(err.Error()+"; "+emailNoAnswerStep))
	}
}

func registerWebsiteEmail(mux *routeMux, a huma.API, o Options) {
	changes := &dnsChangeLimiter{running: map[string]bool{}, began: map[string][]time.Time{}}
	// limit holds a customer's changes to one at a time and a bounded number,
	// per website; done must be called when it admits one.
	limit := func(ctx context.Context, id string) (func(), error) {
		if mayNameOthers(ctx) {
			return func() {}, nil
		}
		wait, why, ok := changes.start(id, dnsChangeNow())
		if ok {
			return func() { changes.done(id) }, nil
		}
		if why == dnsChangeStillOn {
			why = emailStillOn
		} else {
			why = emailTooMany
		}
		return nil, huma.ErrorWithHeaders(huma.Error429TooManyRequests(why), http.Header{"Retry-After": {retryAfter(wait)}})
	}
	// emailSite finds the website, with the broker's email operations;
	// revision, when not 0, must be the website's.
	emailSite := func(ctx context.Context, id string, revision uint64, change bool) (hostaccounts.Account, emailService, error) {
		site, account, err := findWebsite(ctx, o, id)
		switch {
		case err != nil:
			return account, nil, err
		case site.State == partlyDeleted:
			return account, nil, huma.Error409Conflict(websitePartly)
		case account.State == "recovery_required":
			return account, nil, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
		case change && revision == 0:
			return account, nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case change && revision != account.Revision:
			return account, nil, huma.Error409Conflict(websiteStale)
		}
		service, ok := o.Accounts.(emailService)
		if !ok {
			return account, nil, huma.Error503ServiceUnavailable(emailNotSetUp, emailNotSetUpNote)
		}
		return account, service, nil
	}
	registerWebsiteEmailMove(mux, a, o, emailSite)
	registerWebsiteEmailSettings(a, emailSite, limit)
	// zone is the website's DNS zone for the records: hosted here or not, or
	// not read, which never fails the page.
	zone := func(ctx context.Context, id string) (WebsiteEmailDNS, []hostaccounts.DNSRecordSet) {
		service, ok := o.Accounts.(hostaccounts.DNSService)
		if !ok {
			return WebsiteEmailDNS{State: "elsewhere"}, nil
		}
		z, err := service.DNSZone(ctx, id)
		switch {
		case err != nil && !errors.Is(err, hostaccounts.ErrDNSOff), z.Unanswered:
			return WebsiteEmailDNS{State: "unread"}, nil
		case err != nil || !z.Hosted:
			return WebsiteEmailDNS{State: "elsewhere"}, nil
		}
		return WebsiteEmailDNS{State: "hosted", Serial: z.Serial}, z.RecordSets
	}
	registerWebsiteMailHealth(a, o, emailSite, zone)
	// keep is what the host keeps of the zone from a customer.
	keep := func(account hostaccounts.Account) hostaccounts.DNSKeep {
		return hostaccounts.DNSKeep{Aliases: siteAliases(account), Server: slices.Concat(dnsPanelHosts(ownHosts(o), account.Domain), dnsZoneNameservers(o.DNSNameservers, account.Domain))}
	}
	// plan is the records as the page shows them and the sets the DNS action
	// would write, for whoever is asking.
	plan := func(ctx context.Context, account hostaccounts.Account, e hostaccounts.EmailDomain, dns WebsiteEmailDNS, sets []hostaccounts.DNSRecordSet) ([]WebsiteEmailRecord, []emailDNSSet) {
		records, write := emailDNSPlan(e.Records, sets)
		if dns.State != "hosted" {
			for i := range records {
				records[i] = WebsiteEmailRecord{Name: records[i].Name, Type: records[i].Type, Value: records[i].Value, State: "unknown"}
			}
			return records, nil
		}
		if !mayNameOthers(ctx) {
			write = emailKept(records, write, sets, account.Domain, keep(account), emailBlockedKept)
		}
		return records, write
	}
	shown := func(ctx context.Context, account hostaccounts.Account, e hostaccounts.EmailDomain) WebsiteEmail {
		body := WebsiteEmail{
			AccountID: account.ID, Revision: account.Revision, Live: account.State == "active", Available: e.Available, Domain: e.Domain, Hosted: e.Hosted,
			MailHost: e.MailHost, WebmailURL: webmailURL(ctx, o, e), AllowanceMB: e.AllowanceMB, Mailboxes: append([]hostaccounts.Mailbox{}, e.Mailboxes...),
			Forwarders: append([]hostaccounts.Forwarder{}, e.Forwarders...), CatchAll: e.CatchAll, ForwardersOff: e.ForwardersOff, SettingsOff: e.SettingsOff, RepliesUnread: e.RepliesUnread,
			Missing: slices.Clone(e.Missing), MissingMore: e.MissingMore, Version: e.Version,
			Records: []WebsiteEmailRecord{}, DNS: WebsiteEmailDNS{State: "elsewhere"}, Recent: append([]hostaccounts.EmailEvent{}, e.Recent...),
		}
		if body.Domain == "" {
			body.Domain = account.Domain
		}
		if !mayNameOthers(ctx) {
			p, _ := requestPrincipal(ctx)
			// That a forwarder leads to a mailbox, but not whose.
			for i, m := range body.Mailboxes {
				if m.NamedBy != nil {
					body.Mailboxes[i].NamedBy = &hostaccounts.NamedBy{}
				}
			}
			for i := range body.Missing {
				body.Missing[i].NamedBy = nil
			}
			for i := range body.Recent {
				body.Recent[i].Actor = dnsActorFor("customer:"+p.Login, body.Recent[i].Actor)
			}
		}
		return body
	}
	answer := func(ctx context.Context, account hostaccounts.Account, e hostaccounts.EmailDomain) *websiteEmailOutput {
		body := shown(ctx, account, e)
		if len(e.Records) > 0 {
			dns, sets := zone(ctx, account.ID)
			body.DNS = dns
			body.Records, _ = plan(ctx, account, e, dns, sets)
		}
		return &websiteEmailOutput{Body: body}
	}
	mutation := func(id, path, summary, description string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodPost, Path: emailRoute + path, MaxBodyBytes: 4096, BodyReadTimeout: 30 * time.Second,
			SkipValidateBody: true, SkipValidateParams: true, Summary: summary, Description: description}
	}

	huma.Register(a, huma.Operation{OperationID: "get-website-email", Method: http.MethodGet, Path: emailRoute, SkipValidateParams: true,
		Summary:     "Read a website's email",
		Description: "Whether email is on for the website's domain, its mailboxes and allowance, its forwarders and catch-all, the DNS records its mail needs and how the zone on this server stands to them. available is false when the server does not host email.",
	}, func(ctx context.Context, in *websiteInput) (*websiteEmailOutput, error) {
		account, service, err := emailSite(ctx, in.AccountID, 0, false)
		if err != nil {
			return nil, err
		}
		e, err := service.Email(ctx, account.ID)
		switch {
		case errors.Is(err, hostaccounts.ErrEmailOff):
			e, err = hostaccounts.EmailDomain{Domain: account.Domain}, nil
		case errors.Is(err, hostaccounts.ErrUnavailable):
			return nil, huma.Error503ServiceUnavailable(emailNoAnswer, errors.New(err.Error()+"; "+emailNoAnswerStep))
		case err != nil:
			return nil, websiteEmailError(err, "", emailRefused)
		}
		// Stalwart did not answer, and by the journal email was never on. A
		// customer sees it as off; an admin is told, since nothing works
		// until it answers.
		if e.Unanswered && e.Available && mayNameOthers(ctx) {
			return nil, huma.Error503ServiceUnavailable(emailNoAnswer, errors.New(hostaccounts.ErrUnavailable.Error()+"; "+emailNoAnswerStep))
		}
		return answer(ctx, account, e), nil
	})

	// change runs one of the broker's changes: the website found at its
	// revision, live unless anyState, and within the limit.
	change := func(ctx context.Context, id string, revision uint64, anyState, limited bool, over, invalid string,
		work func(account hostaccounts.Account, service emailService) (hostaccounts.EmailDomain, error)) (*websiteEmailOutput, error) {
		account, service, err := emailSite(ctx, id, revision, true)
		if err != nil {
			return nil, err
		}
		if !anyState && account.State != "active" {
			return nil, huma.Error409Conflict(emailNotLive, websiteSuspendedNote)
		}
		if limited {
			done, err := limit(ctx, account.ID)
			if err != nil {
				return nil, err
			}
			defer done()
		}
		e, err := work(account, service)
		if named := (*hostaccounts.ForwarderNamedError)(nil); errors.As(err, &named) && named.By != nil && mayNameOthers(ctx) {
			return nil, huma.Error409Conflict(forwarderNamedRefusal(*named.By), errors.New(err.Error()))
		}
		if err != nil {
			return nil, websiteEmailError(err, over, invalid)
		}
		return answer(ctx, account, e), nil
	}

	huma.Register(a, mutation("enable-website-email", "/enable", "Turn email on for a website",
		"Makes the website's domain a mail domain of this server, with no mailbox yet. 409 when the server does not host email, the website is not live, or the domain is taken."),
		func(ctx context.Context, in *websiteEmailInput[WebsiteEmailAllowanceBody]) (*websiteEmailOutput, error) {
			b := in.Body
			return change(ctx, in.AccountID, b.ExpectedRevision, false, false, "", emailBadEnable, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				return s.EnableEmail(ctx, account.ID, hostaccounts.EnableEmailInput{ExpectedRevision: account.Revision, AllowanceMB: b.AllowanceMB}, siteActor(ctx))
			})
		})
	huma.Register(a, mutation("set-website-email-allowance", "/allowance", "Change a website's email allowance",
		"Sets what the mailboxes' sizes may add up to. 409 when they add up to more already."),
		func(ctx context.Context, in *websiteEmailInput[WebsiteEmailAllowanceBody]) (*websiteEmailOutput, error) {
			b := in.Body
			return change(ctx, in.AccountID, b.ExpectedRevision, false, false, emailOverAllowance, emailBadAllowance, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				return s.SetEmailAllowance(ctx, account.ID, hostaccounts.EmailAllowanceInput{ExpectedRevision: account.Revision, AllowanceMB: b.AllowanceMB}, siteActor(ctx))
			})
		})
	huma.Register(a, mutation("disable-website-email", "/disable", "Turn email off for a website",
		"Removes the mail domain with every mailbox, message and forwarder in it. domain must be the website's own domain. Allowed while the website is suspended, so that it can be deleted."),
		func(ctx context.Context, in *websiteEmailInput[WebsiteEmailDisableBody]) (*websiteEmailOutput, error) {
			b := in.Body
			account, _, err := emailSite(ctx, in.AccountID, b.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			if b.Domain != account.Domain {
				return nil, huma.Error422UnprocessableEntity(emailDomainTyped)
			}
			return change(ctx, in.AccountID, b.ExpectedRevision, true, false, "", emailRefused, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				e, err := s.DisableEmail(ctx, account.ID, hostaccounts.DisableEmailInput{ExpectedRevision: account.Revision, Domain: b.Domain}, siteActor(ctx))
				if err == nil {
					forgetMailCopy(o, account.ID)
				}
				return e, err
			})
		})

	const limited = " A customer's change is refused with 429 and Retry-After while another runs or after 30 within 10 minutes."
	huma.Register(a, mutation("create-website-mailbox", "/mailboxes", "Make a mailbox", "Makes a mailbox of the website's domain with a password and a size."+limited),
		func(ctx context.Context, in *websiteEmailInput[WebsiteMailboxBody]) (*websiteEmailOutput, error) {
			b := in.Body
			return change(ctx, in.AccountID, b.ExpectedRevision, false, true, emailOverNew, emailBadMailbox, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				err := planRoom(ctx, o, account, planMailboxes, func() (int, error) {
					e, err := s.Email(ctx, account.ID)
					return len(e.Mailboxes), err
				})
				if err != nil {
					return hostaccounts.EmailDomain{}, err
				}
				return s.CreateMailbox(ctx, account.ID, hostaccounts.CreateMailboxInput{ExpectedRevision: account.Revision, Name: b.Name, Password: b.Password, QuotaMB: b.QuotaMB}, siteActor(ctx))
			})
		})
	huma.Register(a, mutation("set-website-mailbox-password", "/mailboxes/password", "Give a mailbox a new password", "The old password stops working at once."+limited),
		func(ctx context.Context, in *websiteEmailInput[WebsiteMailboxPasswordBody]) (*websiteEmailOutput, error) {
			b := in.Body
			return change(ctx, in.AccountID, b.ExpectedRevision, false, true, "", emailBadPassword, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				return s.SetMailboxPassword(ctx, account.ID, hostaccounts.MailboxPasswordInput{ExpectedRevision: account.Revision, Name: b.Name, Password: b.Password}, siteActor(ctx))
			})
		})
	huma.Register(a, mutation("set-website-mailbox-quota", "/mailboxes/quota", "Change a mailbox's size", "A size below what the mailbox holds is allowed: it then takes no new mail."+limited),
		func(ctx context.Context, in *websiteEmailInput[WebsiteMailboxQuotaBody]) (*websiteEmailOutput, error) {
			b := in.Body
			return change(ctx, in.AccountID, b.ExpectedRevision, false, true, emailOverSize, emailBadSize, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				return s.SetMailboxQuota(ctx, account.ID, hostaccounts.MailboxQuotaInput{ExpectedRevision: account.Revision, Name: b.Name, QuotaMB: b.QuotaMB}, siteActor(ctx))
			})
		})
	huma.Register(a, mutation("delete-website-mailbox", "/mailboxes/delete", "Delete a mailbox", "Removes the mailbox and every message in it. Its address goes out of the website's forwarders first, a forwarder left with no address is deleted, and a catch-all that leads to the mailbox is turned off."+limited),
		func(ctx context.Context, in *websiteEmailInput[WebsiteMailboxDeleteBody]) (*websiteEmailOutput, error) {
			b := in.Body
			return change(ctx, in.AccountID, b.ExpectedRevision, false, true, "", emailRefused, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				e, err := s.DeleteMailbox(ctx, account.ID, hostaccounts.DeleteMailboxInput{ExpectedRevision: account.Revision, ExpectedVersion: b.ExpectedVersion, Name: b.Name}, siteActor(ctx))
				if err == nil && o.MailCopies != nil {
					o.MailCopies.ForgetMailbox(account.ID, b.Name)
				}
				return e, err
			})
		})

	const forwarderTo = " An address of a domain whose email is on this server must be a mailbox there: a forwarder never leads to another. 422 names the address that is not one, or that the mail server does not take."
	huma.Register(a, mutation("create-website-forwarder", "/forwarders", "Make a forwarder", "Makes an address of the website's domain that has no mailbox and passes its mail to 1 to 10 others. A website has at most 50. 409 when a mailbox or a forwarder has the name, or a forwarder on this server names the address."+forwarderTo+limited),
		func(ctx context.Context, in *websiteEmailInput[WebsiteForwarderBody]) (*websiteEmailOutput, error) {
			b := in.Body
			return change(ctx, in.AccountID, b.ExpectedRevision, false, true, "", emailBadForwarder, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				return s.SetForwarder(ctx, account.ID, hostaccounts.ForwarderInput{ExpectedRevision: account.Revision, Name: b.Name, New: true, To: b.To}, siteActor(ctx))
			})
		})
	huma.Register(a, mutation("change-website-forwarder", "/forwarders/change", "Change where a forwarder's mail goes", "to replaces all the addresses it had."+forwarderTo+limited),
		func(ctx context.Context, in *websiteEmailInput[WebsiteForwarderChangeBody]) (*websiteEmailOutput, error) {
			b := in.Body
			invalid := emailBadForwarder
			if b.ExpectedVersion == "" {
				invalid = emailRefused
			}
			return change(ctx, in.AccountID, b.ExpectedRevision, false, true, "", invalid, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				return s.SetForwarder(ctx, account.ID, hostaccounts.ForwarderInput{ExpectedRevision: account.Revision, ExpectedVersion: b.ExpectedVersion, Name: b.Name, To: b.To}, siteActor(ctx))
			})
		})
	// A suspended website's forwarders and catch-all go on. The admin's own
	// session may stop them; its customer changes nothing until it is resumed.
	const suspended = " While the website is suspended, only the admin may do this."
	huma.Register(a, mutation("delete-website-forwarder", "/forwarders/delete", "Delete a forwarder", "Mail to its address is refused from then on, or goes to the catch-all."+suspended+limited),
		func(ctx context.Context, in *websiteEmailInput[WebsiteForwarderDeleteBody]) (*websiteEmailOutput, error) {
			b := in.Body
			return change(ctx, in.AccountID, b.ExpectedRevision, mayNameOthers(ctx), true, "", emailRefused, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				return s.DeleteForwarder(ctx, account.ID, hostaccounts.DeleteForwarderInput{ExpectedRevision: account.Revision, ExpectedVersion: b.ExpectedVersion, Name: b.Name}, siteActor(ctx))
			})
		})
	huma.Register(a, mutation("set-website-catch-all", "/catch-all", "Choose the mailbox for addresses that do not exist", "The mailbox gets all mail for addresses of the domain that are neither a mailbox nor a forwarder. An empty name turns that off, and such mail is refused. While the website is suspended, only the admin may turn it off, and nobody may choose a mailbox."+limited),
		func(ctx context.Context, in *websiteEmailInput[WebsiteCatchAllBody]) (*websiteEmailOutput, error) {
			b := in.Body
			return change(ctx, in.AccountID, b.ExpectedRevision, b.Name == "" && mayNameOthers(ctx), true, "", emailRefused, func(account hostaccounts.Account, s emailService) (hostaccounts.EmailDomain, error) {
				return s.SetCatchAll(ctx, account.ID, hostaccounts.CatchAllInput{ExpectedRevision: account.Revision, ExpectedVersion: b.ExpectedVersion, Name: b.Name}, siteActor(ctx))
			})
		})

	huma.Register(a, mutation("write-website-email-dns", "/dns", "Write the mail's records into the website's DNS zone",
		"For a zone this server hosts: MX is replaced, the SPF record at the domain gets this server added, DKIM keys are written, and _dmarc only where no DMARC record stands; other values stay. One set at a time, under the rules a customer's DNS changes follow. The zone's serial must still be expected_serial. When one set fails, the answer names those written before it."+limited),
		func(ctx context.Context, in *websiteEmailInput[WebsiteEmailDNSBody]) (*websiteEmailOutput, error) {
			b := in.Body
			account, service, err := emailSite(ctx, in.AccountID, b.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			if b.ExpectedSerial == 0 {
				return nil, huma.Error422UnprocessableEntity(dnsNoSerial)
			}
			if account.State != "active" {
				return nil, huma.Error409Conflict(emailNotLive, websiteSuspendedNote)
			}
			done, err := limit(ctx, account.ID)
			if err != nil {
				return nil, err
			}
			defer done()
			e, err := service.Email(ctx, account.ID)
			if err != nil {
				return nil, websiteEmailError(err, "", emailRefused)
			}
			if !e.Hosted {
				return nil, huma.Error409Conflict(emailNotHosted)
			}
			dns, sets := zone(ctx, account.ID)
			switch {
			case dns.State == "unread":
				return nil, huma.Error503ServiceUnavailable(emailDNSUnread)
			case dns.State != "hosted":
				return nil, huma.Error409Conflict(emailDNSElsewhere)
			case dns.Serial != b.ExpectedSerial:
				return nil, huma.Error409Conflict(dnsStale)
			}
			_, write := plan(ctx, account, e, dns, sets)
			dnsService := o.Accounts.(hostaccounts.DNSService)
			serial := dns.Serial
			var written []emailDNSSet
			for i, set := range write {
				input := hostaccounts.DNSRecordsInput{ExpectedRevision: account.Revision, ExpectedSerial: serial, Name: set.name, Type: set.typ, TTL: set.ttl, Values: set.values}
				// Whose change it is comes from the session, as on the DNS
				// records route.
				if !mayNameOthers(ctx) {
					input.Customer, input.PanelHosts = true, dnsPanelHosts(ownHosts(o), account.Domain)
					input.Nameservers, input.Address = dnsZoneNameservers(o.DNSNameservers, account.Domain), dnsCustomerAddress(o.ServerAddress)
				}
				z, err := dnsService.SetDNSRecords(ctx, account.ID, input, siteActor(ctx))
				if err != nil {
					return nil, dnsWriteFailed(err, "email record", account.Domain, written, write[i:])
				}
				serial, sets = z.Serial, z.RecordSets
				written = append(written, set)
			}
			body := shown(ctx, account, e)
			body.DNS = WebsiteEmailDNS{State: "hosted", Serial: serial}
			body.Records, _ = plan(ctx, account, e, body.DNS, sets)
			for _, set := range written {
				body.Written = append(body.Written, WebsiteEmailWritten{Name: set.name, Type: set.typ})
			}
			return &websiteEmailOutput{Body: body}, nil
		})
}
