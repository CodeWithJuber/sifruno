package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
)

// A website's DNS zone, on its Domains and SSL tab: the zone this server
// hosts in PowerDNS for the website's own domain, through the root broker's
// five DNS operations (internal/hostaccounts/dns.go). The name servers and
// the address the zone starts with come from the panel's own flags
// (--dns-ns1, --dns-ns2 and --dns-ip), never from the request. The routes
// sit under /api/v1/websites/, so the wizard's admission applies: a
// session, and for a POST also Origin and CSRF. An API token is refused
// (tokenRefusedDNS): a token needs neither, and a billing system never
// changes a zone. They are the admin's (customer_routes.go). A change names
// the zone serial the page showed, so two edits never overwrite each other
// unseen.

// WebsiteDNS is the website's zone and what turning DNS hosting on would
// use.
type WebsiteDNS struct {
	AccountID   string                      `json:"account_id"`
	Revision    uint64                      `json:"revision" doc:"The website's revision, for expected_revision."`
	Available   bool                        `json:"available" doc:"This server hosts DNS (PowerDNS installed with install.sh --dns)."`
	Domain      string                      `json:"domain"`
	Hosted      bool                        `json:"hosted" doc:"This server hosts the website's zone."`
	Serial      uint32                      `json:"serial,omitempty" doc:"The zone's serial, for expected_serial."`
	RecordSets  []hostaccounts.DNSRecordSet `json:"record_sets" doc:"The zone's record sets, names relative to the domain (@ is the domain itself)."`
	Recent      []hostaccounts.DNSEvent     `json:"recent" doc:"The website's newest DNS changes, oldest first."`
	Nameservers []string                    `json:"nameservers" doc:"The name servers a new zone names, from the panel's --dns-ns1 and --dns-ns2; empty unless both are set."`
	Address     string                      `json:"address" doc:"The address a new zone's A records point at, from the panel's --dns-ip."`
	Ready       bool                        `json:"ready" doc:"The name servers and address can make a zone; when false, not_ready says why."`
	NotReady    string                      `json:"not_ready,omitempty"`
}

type websiteDNSOutput struct{ Body WebsiteDNS }

// WebsiteDNSEnableBody turns DNS hosting on.
type WebsiteDNSEnableBody struct {
	ExpectedRevision uint64 `json:"expected_revision" doc:"The revision the website had when the page loaded."`
}

// WebsiteDNSRecordsBody replaces one record set, or removes it when values
// is empty.
type WebsiteDNSRecordsBody struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	ExpectedSerial   uint32   `json:"expected_serial" doc:"The zone serial the page showed."`
	Name             string   `json:"name" doc:"The name relative to the domain: @ for the domain, www, or *.shop."`
	Type             string   `json:"type" enum:"A,AAAA,CNAME,MX,TXT"`
	TTL              uint32   `json:"ttl,omitempty" doc:"Seconds, 60 to 86400; omit to remove the set."`
	Values           []string `json:"values,omitempty" doc:"The set's values, at most 100 and together at most 16 KiB; omit to remove the set. MX: priority then host, as 10 mail.example.com."`
}

// WebsiteDNSDisableBody turns DNS hosting off: the zone is removed.
type WebsiteDNSDisableBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedSerial   uint32 `json:"expected_serial"`
}

// WebsiteDNSNameserversBody makes the zone name the panel's name servers.
type WebsiteDNSNameserversBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedSerial   uint32 `json:"expected_serial" doc:"The zone serial the page showed."`
}

type websiteDNSEnableInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDNSEnableBody
}

type websiteDNSRecordsInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDNSRecordsBody
}

type websiteDNSNameserversInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDNSNameserversBody
}

type websiteDNSDisableInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDNSDisableBody
}

const (
	dnsRoute = "/api/v1/websites/sites/{account_id}/dns"
	// A set of 100 values of 4,000 bytes is read whole, so that a set too
	// large for a DNS answer gets that refusal (dnsSetTooLarge).
	dnsBodyLimit = 512 << 10

	dnsNotSetUp       = "This panel cannot manage DNS zones yet, so none are shown. Update Sifruno on the server, then try again."
	dnsOff            = "This server does not host DNS, so there is no zone to manage. Whoever runs the server can add it by running the installer again with --dns."
	dnsRecordsNotLive = "This website is suspended or not set up yet, so its DNS records cannot change. Whoever runs this server can resume it."
	dnsNotLive        = "This website is suspended or not set up yet, so DNS hosting cannot be turned on for it. Whoever runs this server can resume it."
	dnsZoneTaken      = "This server already hosts a DNS zone for this domain, or for a domain around or inside it, or another website uses a name under it, so DNS hosting was not turned on. Check the other websites' domains on this server."
	dnsNameTaken      = "Another website on this server uses that name, so the record was not saved. Choose a name that belongs to this website only."
	dnsCNAMEAlone     = "A CNAME record must be the only record of its name, so the record was not saved. Remove the other records of that name first, or choose another name."
	dnsStale          = "The DNS zone changed after the page loaded it, so nothing was changed. Reload the page to see the zone as it is now, then try again."
	dnsGone           = "This server no longer hosts this website's DNS zone, so nothing was changed. Reload the page to see it as it is now."
	dnsBadRecord      = "The server refused the record as it was written, or the zone would hold more than 500 record sets, so nothing was changed. Check the name, the time to live (60 to 86400 seconds) and each value, then try again."
	dnsSetTooLarge    = "The values of this record are together larger than one DNS answer should carry (16 KiB), so nothing was changed. Shorten them or remove some, then try again."
	dnsBadStart       = "The server refused the panel's name servers or address for a new zone, so DNS hosting was not turned on. Check --dns-ns1, --dns-ns2 and --dns-ip for the panel service, then restart it."
	dnsNSNotReady     = "The panel has no two different name servers or no public IPv4 address set, so the zone's name servers were not changed. Set --dns-ns1, --dns-ns2 and --dns-ip for the panel service, then restart it."
	dnsNSTaken        = "Another website on this server uses one of the name servers' names, so the zone's name servers were not changed. Check --dns-ns1 and --dns-ns2 for the panel service."
	dnsNSCNAME        = "A CNAME record stands at the name of one of the name servers, which needs an address record, so nothing was changed. Remove that CNAME record, then try again."
	dnsNSRefused      = "The server refused to change the zone's name servers, so nothing was changed. The zone may hold 500 record sets already: remove one, then try again."
	dnsRefused        = "The server refused the request as it was sent, so nothing was changed. Reload the page, then try again. If it happens again, the panel and the server may be different versions."
	dnsNoSerial       = "The request did not name the zone's serial, so nothing was changed. Reload the page, then try again."
	dnsNoAnswer       = "The DNS server did not answer, so the zone is not shown. Try again in a minute. If it keeps failing, check the pdns service on this server."
	// The broker makes a change and then reads the zone again: no answer, or
	// a failed one, may come after the change was made.
	dnsNotConfirmed = "The DNS server did not confirm the change, so the panel cannot tell whether it was made. Reload the page to see the zone as it is now before you try again."
	dnsNoNameserver = "The panel does not know two different name servers of this server's own, so DNS hosting cannot be turned on. Run the installer again with --dns, --dns-ns1 and --dns-ns2, giving this server's two name server host names."
	dnsNoAddress    = "The panel's server address is not a public IPv4 address, so a zone would point visitors nowhere. Set --dns-ip for the panel service to this server's public IPv4 address, then restart it."
)

var dnsNotConfirmedNote = errors.New("account service: no answer, or PowerDNS did not confirm the change; if it happens again, check the pdns and sifruno-broker services on the server")

var dnsNotSetUpNote = errors.New("account service: no DNS operations; update Sifruno, then restart the account service (sifruno-broker)")

var dnsMutationPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/dns/(enable|records|nameservers|disable)$`)

// allowedDNSMutation is one of the zone's four POSTs.
func allowedDNSMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && dnsMutationPath.MatchString(r.URL.Path)
}

// prepareDNSJSON bounds and checks a zone change's body before Huma
// decodes it: only the change's own keys, each of its kind.
func prepareDNSJSON(w http.ResponseWriter, r *http.Request) bool {
	revision, serial := wizardField{name: "expected_revision", whole: true}, wizardField{name: "expected_serial", whole: true}
	fields := []wizardField{revision}
	switch m := dnsMutationPath.FindStringSubmatch(r.URL.Path); m[1] {
	case "records":
		return prepareDNSRecordsJSON(w, r)
	case "nameservers", "disable":
		fields = append(fields, serial)
	}
	if !prepareStrictJSONWithin(w, r, fields, 4<<10) {
		return false
	}
	return dnsSerialFits(w, r)
}

// dnsSerialFits refuses an expected_serial too large for a zone serial
// (32 bits) before Huma decodes it.
func dnsSerialFits(w http.ResponseWriter, r *http.Request) bool {
	raw, err := io.ReadAll(r.Body)
	var body struct {
		Serial json.Number `json:"expected_serial"`
	}
	if err != nil || json.Unmarshal(raw, &body) != nil {
		operator.WriteError(w, 400, "invalid_request", "The request must be one JSON object.")
		return false
	}
	if _, err := strconv.ParseUint(string(body.Serial), 10, 32); body.Serial != "" && err != nil {
		operator.WriteError(w, 422, "invalid_request", "expected_serial must be a whole number of at most 32 bits.")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return true
}

// prepareDNSRecordsJSON is prepareDNSJSON for a record set: values is a
// list of text, the rest as in the other changes.
func prepareDNSRecordsJSON(w http.ResponseWriter, r *http.Request) bool {
	fail := func(status int, message string) bool {
		operator.WriteError(w, status, "invalid_request", message)
		return false
	}
	ct, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		return fail(415, "Send the request as JSON.")
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(30 * time.Second))
	defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(io.LimitReader(r.Body, dnsBodyLimit+1))
	if err != nil {
		return fail(400, "The request could not be read.")
	}
	if len(raw) > dnsBodyLimit {
		return fail(413, "The request is larger than 512 KiB.")
	}
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return fail(400, "The request must be one JSON object.")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return fail(400, "The request must be one JSON object.")
	}
	seen := map[string]bool{}
	for d.More() {
		t, _ := d.Token()
		key, _ := t.(string)
		if seen[key] {
			return fail(422, "The request has the field "+key+" more than once.")
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return fail(400, "The request must be one JSON object.")
		}
		value = bytes.TrimSpace(value)
		switch key {
		case "expected_revision", "expected_serial", "ttl":
			bits := 32
			if key == "expected_revision" {
				bits = 64
			}
			// Checked here so Huma never decodes an overflowing number.
			if _, err := strconv.ParseUint(string(value), 10, bits); !wholeNumber.Match(value) || err != nil {
				return fail(422, key+" must be a whole number of at most "+strconv.Itoa(bits)+" bits.")
			}
		case "name", "type":
			if len(value) == 0 || value[0] != '"' {
				return fail(422, key+" must be text.")
			}
		case "values":
			var values []string
			if len(value) == 0 || value[0] != '[' || json.Unmarshal(value, &values) != nil {
				return fail(422, "values must be a list of text.")
			}
		default:
			return fail(422, "The request may hold only expected_revision, expected_serial, name, type, ttl and values.")
		}
	}
	if !seen["expected_revision"] {
		return fail(422, websiteNoRevision)
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	return true
}

// dnsReadiness says whether the panel's flags can make a zone: two
// different name servers and a public IPv4 address. The broker checks them
// again; this only says what to fix before anything is asked.
func dnsReadiness(nameservers []string, address string) string {
	if len(nameservers) != 2 || nameservers[0] == nameservers[1] || !hostaccounts.ValidDNSNameserver(nameservers[0]) || !hostaccounts.ValidDNSNameserver(nameservers[1]) {
		return dnsNoNameserver
	}
	if !hostaccounts.ValidDNSZoneAddress(address) {
		return dnsNoAddress
	}
	return ""
}

// dnsPanelHosts are the panel's own host names (--panel-host) that lie in
// domain's zone: the names the broker keeps pointing at this server. An IP
// address, or a name of another domain, is never one.
func dnsPanelHosts(hosts []string, domain string) []string {
	var in []string
	for _, h := range hosts {
		if h == domain || strings.HasSuffix(h, "."+domain) {
			in = append(in, h)
		}
	}
	return in
}

// tokenRefusedDNS is true on a website's DNS routes, which an API token may
// neither read nor change.
func tokenRefusedDNS(p string) bool {
	rest, ok := strings.CutPrefix(p, "/api/v1/websites/sites/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	return len(parts) >= 2 && parts[1] == "dns"
}

func registerWebsiteDNS(a huma.API, o Options) {
	answer := func(account hostaccounts.Account, z hostaccounts.DNSZone) *websiteDNSOutput {
		notReady := dnsReadiness(o.DNSNameservers, o.ServerAddress)
		return &websiteDNSOutput{Body: WebsiteDNS{
			AccountID: account.ID, Revision: account.Revision, Available: z.Available, Domain: z.Domain, Hosted: z.Hosted, Serial: z.Serial,
			RecordSets: z.RecordSets, Recent: z.Recent, Nameservers: append([]string{}, o.DNSNameservers...), Address: o.ServerAddress,
			Ready: notReady == "", NotReady: notReady,
		}}
	}
	// zoneSite finds the website for a zone read or change, with the
	// broker's DNS operations; revision, when not 0, must be the website's.
	zoneSite := func(ctx context.Context, id string, revision uint64, change bool) (hostaccounts.Account, hostaccounts.DNSService, error) {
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
		service, ok := o.Accounts.(hostaccounts.DNSService)
		if !ok {
			return account, nil, huma.Error503ServiceUnavailable(dnsNotSetUp, dnsNotSetUpNote)
		}
		return account, service, nil
	}
	mutation := func(id, path, summary, description string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodPost, Path: dnsRoute + path, MaxBodyBytes: dnsBodyLimit, BodyReadTimeout: 30 * time.Second,
			SkipValidateBody: true, SkipValidateParams: true, Summary: summary, Description: description}
	}

	huma.Register(a, huma.Operation{OperationID: "get-website-dns", Method: http.MethodGet, Path: dnsRoute, SkipValidateParams: true,
		Summary:     "Read a website's DNS zone",
		Description: "The zone this server hosts for the website's domain, its newest changes, and the name servers and address a new zone would use. available is false when the server does not host DNS.",
	}, func(ctx context.Context, in *websiteInput) (*websiteDNSOutput, error) {
		account, service, err := zoneSite(ctx, in.AccountID, 0, false)
		if err != nil {
			return nil, err
		}
		z, err := service.DNSZone(ctx, account.ID)
		if errors.Is(err, hostaccounts.ErrUnavailable) {
			return nil, huma.Error503ServiceUnavailable(dnsNoAnswer, err)
		}
		if err != nil {
			return nil, websiteDNSError(err, "", dnsRefused)
		}
		return answer(account, z), nil
	})
	huma.Register(a, mutation("enable-website-dns", "/enable", "Host a website's DNS zone on this server",
		"Makes the zone for the website's domain: SOA, the panel's two name servers, and A records pointing at the panel's server address for the domain, www, and each name in the domain that already works here: the website's other domains, the name servers and the panel's own address. 409 when the server does not host DNS, the website is not live, or the zone or one around or inside it is taken."),
		func(ctx context.Context, in *websiteDNSEnableInput) (*websiteDNSOutput, error) {
			account, service, err := zoneSite(ctx, in.AccountID, in.Body.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			if account.State != "active" {
				return nil, huma.Error409Conflict(dnsNotLive, websiteSuspendedNote)
			}
			if why := dnsReadiness(o.DNSNameservers, o.ServerAddress); why != "" {
				return nil, huma.Error409Conflict(why)
			}
			z, err := service.EnableDNS(ctx, account.ID, hostaccounts.EnableDNSInput{ExpectedRevision: account.Revision, Nameservers: slices.Clone(o.DNSNameservers), Address: o.ServerAddress, PanelHosts: dnsPanelHosts(o.PanelHosts, account.Domain)}, siteActor(ctx))
			if err != nil {
				return nil, websiteDNSError(err, dnsZoneTaken, dnsBadStart)
			}
			return answer(account, z), nil
		})
	huma.Register(a, mutation("set-website-dns-records", "/records", "Replace or remove one record set of a website's DNS zone",
		"Replaces the set of the name and type with the values given, or removes it when values is empty. The zone's serial must still be expected_serial. 409 when the zone changed, a CNAME would share its name, or the name is another website's."),
		func(ctx context.Context, in *websiteDNSRecordsInput) (*websiteDNSOutput, error) {
			b := in.Body
			account, service, err := zoneSite(ctx, in.AccountID, b.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			if b.ExpectedSerial == 0 {
				return nil, huma.Error422UnprocessableEntity(dnsNoSerial)
			}
			// The broker changes records only while the account is active.
			if account.State != "active" {
				return nil, huma.Error409Conflict(dnsRecordsNotLive, websiteSuspendedNote)
			}
			z, err := service.SetDNSRecords(ctx, account.ID, hostaccounts.DNSRecordsInput{ExpectedRevision: account.Revision, ExpectedSerial: b.ExpectedSerial, Name: b.Name, Type: b.Type, TTL: b.TTL, Values: b.Values}, siteActor(ctx))
			if err != nil {
				return nil, websiteDNSError(err, dnsNameTaken, dnsBadRecord)
			}
			return answer(account, z), nil
		})
	huma.Register(a, mutation("set-website-dns-nameservers", "/nameservers", "Make a website's DNS zone name the panel's name servers",
		"For a zone made with other name servers: rewrites its NS set, the first name server in its SOA, and an A record at the panel's server address for a name server inside the zone that has none. Every other record stays. The names and the address come from the panel's own options. The zone's serial must still be expected_serial."),
		func(ctx context.Context, in *websiteDNSNameserversInput) (*websiteDNSOutput, error) {
			account, service, err := zoneSite(ctx, in.AccountID, in.Body.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			if in.Body.ExpectedSerial == 0 {
				return nil, huma.Error422UnprocessableEntity(dnsNoSerial)
			}
			if dnsReadiness(o.DNSNameservers, o.ServerAddress) != "" {
				return nil, huma.Error409Conflict(dnsNSNotReady)
			}
			z, err := service.SetDNSNameservers(ctx, account.ID, hostaccounts.DNSNameserversInput{ExpectedRevision: account.Revision, ExpectedSerial: in.Body.ExpectedSerial, Nameservers: slices.Clone(o.DNSNameservers), Address: o.ServerAddress}, siteActor(ctx))
			if errors.Is(err, hostaccounts.ErrDNSNameTaken) {
				return nil, huma.Error409Conflict(dnsNSCNAME, err)
			}
			if err != nil {
				return nil, websiteDNSError(err, dnsNSTaken, dnsNSRefused)
			}
			return answer(account, z), nil
		})
	huma.Register(a, mutation("disable-website-dns", "/disable", "Stop hosting a website's DNS zone on this server",
		"Removes the zone; this server stops answering for the domain. The zone's serial must still be expected_serial."),
		func(ctx context.Context, in *websiteDNSDisableInput) (*websiteDNSOutput, error) {
			account, service, err := zoneSite(ctx, in.AccountID, in.Body.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			if in.Body.ExpectedSerial == 0 {
				return nil, huma.Error422UnprocessableEntity(dnsNoSerial)
			}
			z, err := service.DisableDNS(ctx, account.ID, hostaccounts.DisableDNSInput{ExpectedRevision: account.Revision, ExpectedSerial: in.Body.ExpectedSerial}, siteActor(ctx))
			if err != nil {
				return nil, websiteDNSError(err, "", dnsRefused)
			}
			return answer(account, z), nil
		})
}

// websiteDNSError says what a refused zone read or change means. taken is
// what dns_zone_taken means for this route: a zone around or inside it for
// enable, another website's name for a record; invalid is what a refused
// input means for it. Anything else, no answer first of all, may have come
// after the change was made, so it is never said to have changed nothing.
func websiteDNSError(err error, taken, invalid string) error {
	technical := errors.New(err.Error())
	switch {
	case errors.Is(err, hostaccounts.ErrDNSOff):
		return huma.Error409Conflict(dnsOff, technical)
	case errors.Is(err, hostaccounts.ErrDNSZoneTaken) && taken != "":
		return huma.Error409Conflict(taken, technical)
	case errors.Is(err, hostaccounts.ErrDNSNameTaken):
		return huma.Error409Conflict(dnsCNAMEAlone, technical)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error409Conflict(dnsGone, technical)
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(dnsStale, technical)
	case errors.Is(err, hostaccounts.ErrDNSSetTooLarge):
		return huma.Error422UnprocessableEntity(dnsSetTooLarge, technical)
	case errors.Is(err, hostaccounts.ErrInvalid):
		return huma.Error422UnprocessableEntity(invalid, technical)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
	default:
		return huma.Error503ServiceUnavailable(dnsNotConfirmed, technical, dnsNotConfirmedNote)
	}
}
