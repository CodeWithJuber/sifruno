package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/zonefile"
)

// Importing a zone file into the zone this server hosts for a website
// (issue #159). Two routes beside the zone's others, for whoever may change
// its records, a customer within the same limits: a preview, which changes
// nothing, and the write. Both read the pasted text (internal/zonefile) and
// judge it (dns_import_plan.go) from the start, so the write trusts nothing
// the preview answered: it takes the names and types the person ticked, and
// only where the plan is still the one the person saw. Each record set goes
// through the broker's SetDNSRecords, one at a time, with the zone's serial
// from the write before it. A website moved from cPanel keeps the zone file
// its old server had (internal/wizard, zone.go); a third route reads it,
// for the person to look at and import like any other.

// WebsiteDNSImportPreviewBody is a zone file to look at.
type WebsiteDNSImportPreviewBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Text             string `json:"text" doc:"The zone file, at most 256 KiB and 2,000 records, as cPanel, Cloudflare or BIND writes it. $INCLUDE and $GENERATE are refused."`
}

// WebsiteDNSImportBody takes record sets from a zone file.
type WebsiteDNSImportBody struct {
	ExpectedRevision uint64             `json:"expected_revision"`
	ExpectedSerial   uint32             `json:"expected_serial" doc:"The zone serial the preview answered."`
	ExpectedPlan     string             `json:"expected_plan" doc:"The plan the preview answered."`
	Text             string             `json:"text" doc:"The same zone file the preview was given."`
	Take             []WebsiteDNSImport `json:"take" doc:"The record sets to write, by the name and type the preview gave them."`
}

// WebsiteDNSImport names one record set of the preview.
type WebsiteDNSImport struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// WebsiteDNSImportPreview is what importing the file would do.
type WebsiteDNSImportPreview struct {
	AccountID  string                   `json:"account_id"`
	Revision   uint64                   `json:"revision"`
	Domain     string                   `json:"domain"`
	Serial     uint32                   `json:"serial" doc:"The zone's serial, for expected_serial."`
	Plan       string                   `json:"plan" doc:"What this answer says, as one short text, for expected_plan: what the panel would write can change while the zone and the website do not, as when email is turned on."`
	Records    []WebsiteDNSImportRecord `json:"records" doc:"In the file's order."`
	TTLLimited bool                     `json:"ttl_limited" doc:"The file gives a record a time to live outside 60 to 86400 seconds; it gets the nearest."`
	HasMX      bool                     `json:"has_mx" doc:"The zone says where the domain's mail goes already, or this server takes it. When false and no MX record is taken, mail for the domain is sent to the website's server, which does not take it."`
}

// digest is p's Plan: another one for a preview that says anything else.
func (p WebsiteDNSImportPreview) digest() string {
	p.Plan = ""
	raw, _ := json.Marshal(p) // of strings, numbers and booleans, which has no error
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type websiteDNSImportPreviewInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDNSImportPreviewBody
}

type websiteDNSImportPreviewOutput struct{ Body WebsiteDNSImportPreview }

type websiteDNSImportInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDNSImportBody
}

// WebsiteDNSOldZone is the zone file kept from a move.
type WebsiteDNSOldZone struct {
	AccountID string `json:"account_id"`
	Domain    string `json:"domain"`
	ReadAt    string `json:"read_at" doc:"When the move read it on the old server, RFC 3339."`
	Text      string `json:"text" doc:"The zone file, for the import's text."`
}

type websiteDNSOldZoneOutput struct{ Body WebsiteDNSOldZone }

const (
	// A text of 256 KiB takes more room in JSON, and 2,000 names beside it.
	dnsImportBodyLimit = 1 << 20

	dnsImportNoText    = "The request holds no zone file, so nothing was read. Paste its text or choose the file, then try again."
	dnsImportEmpty     = "There is no DNS record in this text, so there is nothing to take over. Paste the zone file as your old host gave it, with one record on each line."
	dnsImportTooLarge  = "This zone file is larger than 256 KiB, so it was not read. Paste only the records you need, in parts."
	dnsImportTooMany   = "This zone file holds more than 2,000 records, so it was not read. Paste only the records you need, in parts."
	dnsImportDirective = "This zone file says $INCLUDE or $GENERATE, which read other files or make many records at once, so it was not read. Remove those lines, then try again."
	dnsImportNoMail    = "The mail server did not answer, so the panel cannot tell which mail records belong to this server, and nothing was changed. Try again in a minute. If it keeps failing, whoever runs this server can check it."
	dnsImportNoneTaken = "No record was ticked, so nothing was changed. Tick the records to take over, then try again."
	dnsImportMoved     = "Something these records depend on changed since you looked at them, so they would not be written as shown, and nothing was changed. Look at the records again, then try again."
	dnsOldNone         = "No DNS records of the old server are kept for this website. Download the zone file from the domain's old DNS host and import that."
	dnsOldUnread       = "The old server's DNS records are kept with this website's move, but could not be read. Reload the page and try again. If it keeps failing, download the zone file from the domain's old DNS host and import that."
	dnsImportFull      = "With these records the zone would be larger than this server hosts (500 names and types, 512 KiB together), so nothing was changed. Tick fewer records, then try again."
)

// dnsImportSyntax and dnsImportOtherZone say what is wrong with a text.
func dnsImportSyntax(e *zonefile.SyntaxError) string {
	near := ""
	if e.Near != "" {
		near = ", near " + strconv.Quote(e.Near)
	}
	return "Line " + strconv.Itoa(e.Line) + " of this text is not a DNS record" + near + ", so nothing was read. Correct or remove that line, then try again."
}

func dnsImportOtherZone(zone, domain string) string {
	return "This is the zone file of " + zone + ", not of " + domain + ", so it was not read. Its short names would become names of the wrong domain. Choose the file of " + domain + "."
}

func dnsImportUnnamed(host, record string) string {
	return "The record " + record + " sends mail to " + host + ", which would have no address in the zone, so nothing was changed. Tick the record that gives " + host + " its address too, or leave the MX record out."
}

func dnsImportMailHere(host, record string) string {
	return "The record " + record + " sends mail to " + host + ", which would lead to this server, and it does not take the domain's mail, so nothing was changed. Tick the record that gives " + host + " the old mail server's address too, or leave the MX record out."
}

// dnsImportError says why a text was not read.
func dnsImportError(err error, domain string) error {
	var syntax *zonefile.SyntaxError
	var other *zonefile.OtherZoneError
	message := dnsImportEmpty
	switch {
	case errors.As(err, &syntax):
		message = dnsImportSyntax(syntax)
	case errors.As(err, &other):
		message = dnsImportOtherZone(other.Zone, domain)
	case errors.Is(err, zonefile.ErrTooLarge):
		message = dnsImportTooLarge
	case errors.Is(err, zonefile.ErrTooMany):
		message = dnsImportTooMany
	case errors.Is(err, zonefile.ErrDirective):
		message = dnsImportDirective
	}
	return huma.Error422UnprocessableEntity(message)
}

// allowedDNSImport is the import's write, which makes many changes.
func allowedDNSImport(r *http.Request) bool {
	return allowedDNSMutation(r) && strings.HasSuffix(r.URL.Path, "/dns/import")
}

// dnsImporting is what the import's routes share with the zone's others
// (registerWebsiteDNS).
type dnsImporting struct {
	o        Options
	changes  *dnsChangeLimiter
	zoneSite func(ctx context.Context, id string, revision uint64, change bool) (hostaccounts.Account, hostaccounts.DNSService, error)
	answer   func(ctx context.Context, account hostaccounts.Account, z hostaccounts.DNSZone) *websiteDNSOutput
}

// dnsImportPlan is what a text would do to a website's zone, and what that
// was judged by.
type dnsImportPlan struct {
	account hostaccounts.Account
	service hostaccounts.DNSService
	zone    hostaccounts.DNSZone
	facts   dnsImportFacts
	preview WebsiteDNSImportPreview
}

// plan reads the website, its zone and the text, and says what each of the
// file's records would do.
func (d dnsImporting) plan(ctx context.Context, id string, revision uint64, text string) (dnsImportPlan, error) {
	fail := func(err error) (dnsImportPlan, error) { return dnsImportPlan{}, err }
	account, service, err := d.zoneSite(ctx, id, revision, true)
	switch {
	case err != nil:
		return fail(err)
	case account.State != "active":
		return fail(huma.Error409Conflict(dnsRecordsNotLive, websiteSuspendedNote))
	case text == "":
		return fail(huma.Error422UnprocessableEntity(dnsImportNoText))
	}
	file, err := zonefile.Read(text, account.Domain)
	if err != nil {
		return fail(dnsImportError(err, account.Domain))
	}
	z, err := service.DNSZone(ctx, account.ID)
	switch {
	case errors.Is(err, hostaccounts.ErrUnavailable), err == nil && z.Unanswered:
		return fail(huma.Error503ServiceUnavailable(dnsNoAnswer, dnsNote(hostaccounts.ErrUnavailable, dnsNoAnswerStep)))
	case err != nil:
		return fail(websiteDNSError(err, "", dnsRefused))
	case !z.Hosted:
		return fail(huma.Error409Conflict(dnsGone))
	}
	facts := dnsImportFacts{
		domain: account.Domain, zone: z.RecordSets, customer: !mayNameOthers(ctx),
		keep: hostaccounts.DNSKeep{Aliases: siteAliases(account), Address: dnsCustomerAddress(d.o.ServerAddress),
			Server: slices.Concat(dnsPanelHosts(ownHosts(d.o), account.Domain), dnsZoneNameservers(d.o.DNSNameservers, account.Domain))},
	}
	if facts.others, err = d.otherNames(ctx, account); err != nil {
		return fail(err)
	}
	if mail, ok := d.o.Accounts.(emailService); ok {
		e, err := mail.Email(ctx, account.ID)
		if err != nil && !errors.Is(err, hostaccounts.ErrEmailOff) {
			return fail(huma.Error503ServiceUnavailable(dnsImportNoMail, errors.New(err.Error()+"; "+emailNoAnswerStep)))
		}
		facts.hosted, facts.mail = err == nil && e.Hosted, e.Records
	}
	preview := WebsiteDNSImportPreview{AccountID: account.ID, Revision: account.Revision, Domain: account.Domain, Serial: z.Serial, Records: planDNSImport(file, facts)}
	preview.HasMX = facts.hosted || slices.ContainsFunc(z.RecordSets, func(s hostaccounts.DNSRecordSet) bool { return s.Name == "@" && s.Type == "MX" })
	preview.TTLLimited = slices.ContainsFunc(file, func(s zonefile.Set) bool {
		return !s.Outside && hostaccounts.DNSTypeHosted(s.Type) && hostaccounts.DNSTTL(s.TTL) != s.TTL
	})
	preview.Plan = preview.digest()
	return dnsImportPlan{account, service, z, facts, preview}, nil
}

// otherNames are the names inside the website's domain that other accounts
// serve. The list does not hold a redirect's own domain; the broker, which
// knows it, refuses that one at the write.
func (d dnsImporting) otherNames(ctx context.Context, account hostaccounts.Account) ([]string, error) {
	accounts, err := d.o.Accounts.List(ctx)
	if err != nil {
		return nil, websitesListFailed(err)
	}
	var names []string
	for _, other := range accounts {
		if other.ID != account.ID {
			names = append(names, dnsPanelHosts(append([]string{other.Domain}, siteAliases(other)...), account.Domain)...)
		}
	}
	return names, nil
}

// dnsImportTaken are the record sets to write for what was ticked, MX
// last, since it moves the mail: a name it gives must have its address by
// then. ok is false when the plan does not offer one of them.
func dnsImportTaken(records []WebsiteDNSImportRecord, take []WebsiteDNSImport) (write []emailDNSSet, ok bool) {
	var last []emailDNSSet
	seen := map[WebsiteDNSImport]bool{}
	for _, t := range take {
		i := slices.IndexFunc(records, func(r WebsiteDNSImportRecord) bool { return r.Name == t.Name && r.Type == t.Type && len(r.After) > 0 })
		if i < 0 {
			return nil, false
		}
		if seen[t] {
			continue
		}
		seen[t] = true
		set := emailDNSSet{t.Name, t.Type, records[i].TTL, records[i].After}
		if t.Type == "MX" {
			last = append(last, set)
		} else {
			write = append(write, set)
		}
	}
	return append(write, last...), true
}

// dnsImportResult is the zone as the writes would leave it.
func dnsImportResult(zone []hostaccounts.DNSRecordSet, write []emailDNSSet) []hostaccounts.DNSRecordSet {
	out := slices.Clone(zone)
	for _, w := range write {
		set := hostaccounts.DNSRecordSet{Name: w.name, Type: w.typ, TTL: w.ttl, Values: w.values}
		if i := slices.IndexFunc(out, func(s hostaccounts.DNSRecordSet) bool { return strings.EqualFold(s.Name, w.name) && s.Type == w.typ }); i >= 0 {
			out[i] = set
		} else {
			out = append(out, set)
		}
	}
	return out
}

// dnsImportNoHost says why an MX record of write would lose mail in zone, ""
// when none would: a host inside the domain has no address there, or it is
// this server, which takes no mail for the domain, and records, the preview,
// did not say so.
func dnsImportNoHost(facts dnsImportFacts, zone []hostaccounts.DNSRecordSet, records []WebsiteDNSImportRecord, write []emailDNSSet) string {
	facts.zone = zone
	p := newDNSImporter(facts)
	for _, w := range write {
		if w.typ != "MX" {
			continue
		}
		known := facts.hosted || slices.ContainsFunc(records, func(r WebsiteDNSImportRecord) bool {
			return r.Name == w.name && r.Type == w.typ && r.Note == importMXHere
		})
		for _, v := range w.values {
			_, host, _ := strings.Cut(v, " ")
			switch address, here := p.reaches(strings.ToLower(host)); {
			case !address:
				return dnsImportUnnamed(host, emailSetName(facts.domain, w))
			case here && !known:
				return dnsImportMailHere(host, emailSetName(facts.domain, w))
			}
		}
	}
	return ""
}

func registerDNSImport(a huma.API, d dnsImporting) {
	operation := func(id, path, summary, description string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodPost, Path: dnsRoute + path, MaxBodyBytes: dnsImportBodyLimit, BodyReadTimeout: 30 * time.Second,
			SkipValidateBody: true, SkipValidateParams: true, Summary: summary, Description: description}
	}
	huma.Register(a, huma.Operation{
		OperationID: "get-website-dns-old-zone", Method: http.MethodGet, Path: dnsRoute + "/import/old",
		SkipValidateParams: true, Summary: "Read the DNS zone file kept from a website's move",
		Description: "The zone file the move from cPanel read for the website's domain, as text, for the import's preview. It is what the old server's own DNS held then, whether or not the domain used it. 404 when none is kept.",
	}, func(ctx context.Context, in *websiteInput) (*websiteDNSOldZoneOutput, error) {
		account, _, err := d.zoneSite(ctx, in.AccountID, 0, false)
		if err != nil {
			return nil, err
		}
		if d.o.Wizard == nil {
			return nil, huma.Error404NotFound(dnsOldNone)
		}
		at := d.o.Wizard.OldZoneAt(account.ID, account.Domain)
		text, err := d.o.Wizard.OldZone(account.ID, account.Domain)
		switch {
		case err != nil:
			return nil, huma.Error503ServiceUnavailable(dnsOldUnread, errors.New(err.Error()))
		case at == "" || text == "":
			return nil, huma.Error404NotFound(dnsOldNone)
		}
		return &websiteDNSOldZoneOutput{Body: WebsiteDNSOldZone{AccountID: account.ID, Domain: account.Domain, ReadAt: at, Text: text}}, nil
	})
	huma.Register(a, operation("preview-website-dns-import", "/import/preview", "Preview importing a zone file into a website's DNS zone",
		"Reads the text and says for each record set whether it is new, there already, joins or replaces what is there, or is left out and why. Changes nothing. 422 names the first line that is not a record."),
		func(ctx context.Context, in *websiteDNSImportPreviewInput) (*websiteDNSImportPreviewOutput, error) {
			plan, err := d.plan(ctx, in.AccountID, in.Body.ExpectedRevision, in.Body.Text)
			if err != nil {
				return nil, err
			}
			return &websiteDNSImportPreviewOutput{Body: plan.preview}, nil
		})
	huma.Register(a, operation("import-website-dns-records", "/import", "Import records from a zone file into a website's DNS zone",
		"Reads and judges the text again, then writes the record sets named in take, one at a time, MX last. The zone's serial must still be expected_serial, and what the text would do still expected_plan. 422, with nothing written, when the plan changed or does not offer one of them, the zone would be too large, or an MX record would name a host without an address, or one of this server when it does not take the domain's mail and the preview did not say so. When a write fails, the answer names the records written before it. A customer's import counts as one change: it is refused with 429 and Retry-After while another runs or after 30 changes within 10 minutes."),
		func(ctx context.Context, in *websiteDNSImportInput) (*websiteDNSOutput, error) {
			b := in.Body
			if b.ExpectedSerial == 0 {
				return nil, huma.Error422UnprocessableEntity(dnsNoSerial)
			}
			plan, err := d.plan(ctx, in.AccountID, b.ExpectedRevision, b.Text)
			if err != nil {
				return nil, err
			}
			account, z := plan.account, plan.zone
			if z.Serial != b.ExpectedSerial {
				return nil, huma.Error409Conflict(dnsStale)
			}
			if plan.preview.Plan != b.ExpectedPlan {
				return nil, huma.Error422UnprocessableEntity(dnsImportMoved)
			}
			if len(b.Take) == 0 {
				return nil, huma.Error422UnprocessableEntity(dnsImportNoneTaken)
			}
			write, ok := dnsImportTaken(plan.preview.Records, b.Take)
			if !ok {
				return nil, huma.Error422UnprocessableEntity(dnsImportMoved)
			}
			after := dnsImportResult(z.RecordSets, write)
			if !hostaccounts.DNSSetsFit(after) {
				return nil, huma.Error422UnprocessableEntity(dnsImportFull)
			}
			if why := dnsImportNoHost(plan.facts, after, plan.preview.Records, write); why != "" {
				return nil, huma.Error422UnprocessableEntity(why)
			}
			// Whose change it is comes from the session, as on the records
			// route.
			customer := !mayNameOthers(ctx)
			if customer {
				wait, why, ok := d.changes.start(account.ID, dnsChangeNow())
				if !ok {
					return nil, huma.ErrorWithHeaders(huma.Error429TooManyRequests(why), http.Header{"Retry-After": {retryAfter(wait)}})
				}
				defer d.changes.done(account.ID)
			}
			// Writing goes on when the browser goes away: half an import is
			// harder to finish than a whole one.
			work := context.WithoutCancel(ctx)
			for i, set := range write {
				input := hostaccounts.DNSRecordsInput{ExpectedRevision: account.Revision, ExpectedSerial: z.Serial, Name: set.name, Type: set.typ, TTL: set.ttl, Values: set.values}
				if customer {
					input.Customer, input.PanelHosts = true, dnsPanelHosts(ownHosts(d.o), account.Domain)
					input.Nameservers, input.Address = dnsZoneNameservers(d.o.DNSNameservers, account.Domain), dnsCustomerAddress(d.o.ServerAddress)
				}
				next, err := plan.service.SetDNSRecords(work, account.ID, input, siteActor(ctx))
				if err != nil {
					return nil, dnsWriteFailed(err, "record", account.Domain, write[:i], write[i:])
				}
				z = next
			}
			return d.answer(ctx, account, z), nil
		})
}
