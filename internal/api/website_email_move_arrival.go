package api

import (
	"cmp"
	"context"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// Where the domain's new mail arrives, as other mail servers see it: its MX
// records, asked of this server's own resolver just now. The card of a moved
// website goes by it, so that nobody ends a move while people still write to
// the old server. The names are not from the request: the website's domain,
// and what its MX records name. The limits are those of "Check now"
// (dns_check.go), counted for this route by itself.

// The states of a domain's new mail beside the DNS check's.
const (
	mailHere      = "here"
	mailElsewhere = "elsewhere"
	mailRefused   = "no_mail"
)

// WebsiteMailArrival is what the MX look says.
type WebsiteMailArrival struct {
	CheckedAt string            `json:"checked_at" doc:"When this server finished looking, RFC 3339 in UTC."`
	MailHost  string            `json:"mail_host" doc:"This server's own mail host, which the records were compared with."`
	State     string            `json:"state" enum:"here,partly_here,elsewhere,no_record,no_mail,not_checked" doc:"here: every MX record names mail_host. partly_here: some do, and mail can arrive at the others too. elsewhere: none does. no_record: the domain has no MX record, so other mail servers send its mail to the domain's own address, which address is about. no_mail: its MX record says that it takes no mail at all (RFC 7505). not_checked: the lookup did not answer in time or failed. This is what this server's resolver sees, and it may hold an answer from before a change; other mail servers may as well."`
	Records   []WebsiteMXRecord `json:"records" doc:"The domain's MX records, those that are tried first at the front, at most 16."`
	Address   *WebsiteDNSName   `json:"address,omitempty" doc:"With no_record: where the domain's own addresses (A and AAAA) lead, compared with this server's public address. Absent when the panel does not know that address."`
	Problem   string            `json:"problem,omitempty" enum:"timeout,failed" doc:"With not_checked only."`
	Technical string            `json:"technical,omitempty" doc:"With not_checked only: the failed lookup in the resolver's own words, for Technical details."`
}

// WebsiteMXRecord is one MX record.
type WebsiteMXRecord struct {
	Host       string          `json:"host" doc:"The mail server it names, lowercase, without the final dot. A single dot, which stands alone, is the root: no mail goes there."`
	Preference uint16          `json:"preference" doc:"The lowest number is tried first."`
	Ours       bool            `json:"ours" doc:"It names mail_host."`
	Address    *WebsiteDNSName `json:"address,omitempty" doc:"Where that name's addresses (A and AAAA) lead, compared with this server's public address: a record can name another host that leads here, such as the domain itself, or mail_host while that does not. Of mail_host only the record type of the public address is asked for: its other address may be this server's too, and the panel cannot tell. Absent when the panel does not know this server's public address, and for a single dot."`
	Local      bool            `json:"local,omitempty" doc:"With ours: on this server mail_host has a loopback address, which mostly comes from its own hosts file and does not say where other mail servers go. address is not_checked then, without a problem, and technical says what was found."`
}

// registerWebsiteMailArrival takes emailSite, which finds a website, and
// operation, which describes a route of the move.
func registerWebsiteMailArrival(a huma.API, o Options,
	operation func(id, method, path, summary, description string) huma.Operation,
	emailSite func(ctx context.Context, id string, revision uint64, change bool) (hostaccounts.Account, emailService, error)) {
	limits, lookup := newDNSCheckLimiter(), dnsLookup
	type output struct{ Body WebsiteMailArrival }
	huma.Register(a, operation("get-website-mail-arrival", http.MethodGet, "/arrival", "Where the domain's new mail arrives now",
		"Looks the domain's MX records up with this server's own resolver, within a few seconds, and compares them with this server's mail host. Changes nothing. 429 with Retry-After when the last look is still on or ended a moment ago."),
		func(ctx context.Context, in *websiteInput) (*output, error) {
			account, service, err := emailSite(ctx, in.AccountID, 0, false)
			if err != nil {
				return nil, err
			}
			email, err := service.Email(ctx, account.ID)
			switch {
			case err != nil:
				return nil, emailMoveError(err, account.Domain, false)
			case !email.Available:
				return nil, emailMoveError(hostaccounts.ErrEmailOff, account.Domain, false)
			case !email.Hosted || email.MailHost == "":
				return nil, emailMoveError(hostaccounts.ErrEmailNotHosted, account.Domain, false)
			}
			wait, why, ok := limits.start(account.ID, dnsCheckNow())
			if !ok {
				return nil, huma.ErrorWithHeaders(huma.Error429TooManyRequests(why), http.Header{"Retry-After": {retryAfter(wait)}})
			}
			defer func() { limits.done(account.ID, dnsCheckNow()) }()
			ctx, cancel := context.WithTimeout(ctx, dnsCheckLimit)
			defer cancel()
			body := lookMailArrival(ctx, lookup, account.Domain, email.MailHost, websitePointTo(o.ServerAddress))
			body.CheckedAt = dnsCheckNow().UTC().Format(time.RFC3339)
			return &output{body}, nil
		})
}

// lookMailArrival asks for the domain's MX records, and then where the names
// in them lead. A name leads here when all its addresses do: a sender takes
// the AAAA record first when there is one. pointTo is this server's public
// address, nil when the panel does not know it.
func lookMailArrival(ctx context.Context, lookup DNSLookup, domain, mailHost string, pointTo *WebsitePointTo) WebsiteMailArrival {
	out := WebsiteMailArrival{MailHost: mxHost(mailHost), Records: []WebsiteMXRecord{}}
	found, err := lookup.LookupMX(ctx, domain+".")
	records := mxRecords(found, out.MailHost)
	out.State = mailArrivalState(records)
	// There may be records beside an error, one of which could not be read.
	if why := dnsProblem(err); why != "" {
		out.State, out.Problem, out.Technical = dnsNotChecked, why, "MX record: "+dnsErrorText(err, true)
	}
	out.Records = append(out.Records, records[:min(len(records), dnsCheckAddresses)]...)
	if pointTo == nil || out.Problem != "" {
		return out
	}
	var own, names []string
	for _, r := range out.Records {
		switch {
		case r.Ours:
			own = []string{r.Host}
		case r.Host != "." && !slices.Contains(names, r.Host):
			names = append(names, r.Host)
		}
	}
	if out.State == dnsNoRecord {
		names = []string{domain}
	}
	var led []WebsiteDNSName
	var wg sync.WaitGroup
	wg.Go(func() { led = checkDNSNames(ctx, lookup, own, []string{pointTo.Type}, *pointTo, true) })
	others := checkDNSNames(ctx, lookup, names, []string{"A", "AAAA"}, *pointTo, true)
	wg.Wait()
	local := len(led) > 0 && notForOthers(&led[0])
	for _, name := range append(led, others...) {
		if out.State == dnsNoRecord {
			out.Address = &name
		}
		for i := range out.Records {
			if out.Records[i].Host == name.Name {
				out.Records[i].Address, out.Records[i].Local = &name, local && out.Records[i].Ours
			}
		}
	}
	return out
}

// notForOthers says whether this server's own mail host has a loopback
// address here, and then takes the answer for none. The resolver reads
// /etc/hosts first, where a server often has its own name.
func notForOthers(name *WebsiteDNSName) bool {
	if !slices.ContainsFunc(name.Addresses, func(a string) bool { addr, err := netip.ParseAddr(a); return err == nil && addr.IsLoopback() }) {
		return false
	}
	name.State = dnsNotChecked
	name.Technical = "On this server " + name.Name + " has the address " + strings.Join(name.Addresses, ", ") + ". A loopback address mostly comes from the server's own hosts file (/etc/hosts) and does not say where other mail servers go."
	return true
}

// mxHost puts the name of a mail server in one form, to compare and to show.
func mxHost(name string) string {
	return cmp.Or(strings.ToLower(strings.TrimSuffix(name, ".")), ".")
}

func mxRecords(found []*net.MX, mailHost string) []WebsiteMXRecord {
	out := make([]WebsiteMXRecord, 0, len(found))
	for _, r := range found {
		host := mxHost(r.Host)
		if host == "." && len(found) > 1 {
			continue // beside others it is an error, and no mail goes to it
		}
		out = append(out, WebsiteMXRecord{Host: host, Preference: r.Pref, Ours: host == mailHost})
	}
	slices.SortFunc(out, func(x, y WebsiteMXRecord) int {
		return cmp.Or(cmp.Compare(x.Preference, y.Preference), cmp.Compare(x.Host, y.Host))
	})
	return slices.Compact(out)
}

// mailArrivalState says what the records mean. A sender goes on to a higher
// number when the first does not answer, so one that names another server is
// a place where mail can arrive.
func mailArrivalState(records []WebsiteMXRecord) string {
	ours := func(r WebsiteMXRecord) bool { return r.Ours }
	switch {
	case len(records) == 0:
		return dnsNoRecord
	case len(records) == 1 && records[0].Host == ".":
		return mailRefused
	case !slices.ContainsFunc(records, ours):
		return mailElsewhere
	case slices.ContainsFunc(records, func(r WebsiteMXRecord) bool { return !r.Ours }):
		return dnsPartlyHere
	}
	return mailHere
}
