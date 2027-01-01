package api

import (
	"context"
	"errors"
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/miekg/dns"
	"sifruno/internal/hostaccounts"
)

// "Check now" on a website's Domains and SSL page: what DNS says right now
// for the names the Main domain's card lists, compared with this server's
// public address (--dns-ip, websitePointTo). It only reads. It looks up the
// website's own names and never a name from the request: the domain, and
// www.<domain> when that is one of the website's own domains, as the card
// lists them (recordNames in web/src/lib/dns-help.ts). Each name is asked
// for its A and AAAA records with this server's resolver, all within a few
// seconds. While this server hosts the domain's zone, the check also asks
// which name servers the domain has, and compares them with the zone's own,
// so the page can say whether the registrar points here yet; and which DS
// records it has, since a wrong one breaks the domain (dns_ds.go). So that
// nobody can make the server hammer DNS, a website has one check at a time
// and a few seconds between checks, and the server runs a few checks at once
// in all; a check asked for too soon gets 429 with Retry-After.

// DNSLookup asks DNS for a name's addresses, name servers and mail servers:
// *net.Resolver's LookupNetIP, with network "ip4" (A records) or "ip6" (AAAA
// records), its LookupNS (NS records) and its LookupMX (MX records, for
// website_email_move_arrival.go). LookupDS gives the name's DS records, and
// no error when the parent zone says there are none. For Mail health
// (website_mail_health.go): LookupTXT is *net.Resolver's (TXT records, the
// strings of each joined); LookupAddr gives the names of an address's PTR
// records, and LookupAt a name's records of one type, asked of one name
// server itself or of this server's resolvers, both never from /etc/hosts
// (dns_ask.go).
type DNSLookup interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
	LookupNS(ctx context.Context, name string) ([]*net.NS, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupDS(ctx context.Context, name string) (dsRecords, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupAddr(ctx context.Context, addr string) ([]string, error)
	LookupAt(ctx context.Context, at netip.Addr, name string, qtype uint16) ([]dns.RR, error)
}

var (
	// dnsLookup is the resolver a check asks, read when the route is
	// registered: this server's own, through Go's resolver
	// (/etc/resolv.conf, and /etc/hosts where nsswitch.conf names it).
	// Tests replace it, so no test asks the network.
	dnsLookup DNSLookup = systemDNS{Resolver: &net.Resolver{PreferGo: true}, config: "/etc/resolv.conf"}
	// dnsCheckLimit is the time one check may take, its lookups together.
	dnsCheckLimit = 4 * time.Second
	// dnsCheckInterval is the least time from the end of a website's
	// check to the start of its next one.
	dnsCheckInterval = 5 * time.Second
	// dnsCheckRunning is how many checks the server runs at once, all
	// websites together.
	dnsCheckRunning = 8
	// dnsCheckNow is the clock the limits read; tests set it.
	dnsCheckNow = time.Now
)

// dnsCheckAddresses is the most addresses an answer lists for one name, and
// the most name servers for a domain; the state is decided on all of them.
const dnsCheckAddresses = 16

// The states of a name, and why one could not be checked.
const (
	dnsPointsHere      = "points_here"
	dnsPartlyHere      = "partly_here"
	dnsPointsElsewhere = "points_elsewhere"
	dnsNoRecord        = "no_record"
	dnsNotChecked      = "not_checked"

	dnsTimeout = "timeout"
	dnsFailed  = "failed"
)

// WebsiteDNSCheck is what DNS said just now about the names a website's
// Main domain card lists.
type WebsiteDNSCheck struct {
	CheckedAt string           `json:"checked_at" doc:"When this server finished looking the names up, RFC 3339 in UTC."`
	PointTo   WebsitePointTo   `json:"point_to" doc:"The address the names were compared with: this server's public address and its record type, as the website's read gives it."`
	Names     []WebsiteDNSName `json:"names" doc:"One entry per name the website's Main domain card lists: its domain, then www.<domain> when that is one of the website's own domains. Apart from name_servers and ds, no other name is ever looked up."`
	// The page shows this under the zone, so an answer without it changes
	// nothing else on the page.
	NameServers *WebsiteDNSNameServers `json:"name_servers,omitempty" doc:"The name servers DNS gives for the domain, compared with those of the zone this server hosts for it. Absent when this server hosts no zone for the domain, or could not read the zone in the check's few seconds."`
	DS          *WebsiteDNSDS          `json:"ds,omitempty" doc:"The DS records the domain has at its registrar (DNSSEC), compared with the zone this server hosts for it. Present and absent with name_servers."`
}

// WebsiteDNSNameServers is what DNS said about a hosted zone's domain: which
// name servers it has, and whether the zone's own lead to this server.
type WebsiteDNSNameServers struct {
	State     string           `json:"state" enum:"points_here,partly_here,points_elsewhere,no_record,not_checked" doc:"points_here: the domain has exactly the zone's name servers. partly_here: it has some of them and others, or not all of them. points_elsewhere: it has none of them. no_record: DNS gives no name server for the domain. not_checked: the lookup did not answer in time or failed; problem says which. This is what this server's resolver sees, and it may hold an answer from before a change at the registrar."`
	Expected  []string         `json:"expected" doc:"The hosted zone's own name servers, which the domain's registrar must name, at most 16."`
	Found     []string         `json:"found" doc:"The domain's name servers as this server's resolver gave them, lowercase, without the final dot, sorted, at most 16."`
	Addresses []WebsiteDNSName `json:"addresses" doc:"One entry per expected name server: where its own A record leads, compared with point_to. A name server that does not lead to this server cannot answer from this zone. Empty when point_to is not an IPv4 address."`
	Problem   string           `json:"problem,omitempty" enum:"timeout,failed" doc:"With not_checked only, as for a name."`
	Technical string           `json:"technical,omitempty" doc:"With not_checked only, as for a name."`
}

// WebsiteDNSName is one name's answer.
type WebsiteDNSName struct {
	Name      string   `json:"name" doc:"The name looked up."`
	State     string   `json:"state" enum:"points_here,partly_here,points_elsewhere,no_record,not_checked" doc:"points_here: this server's address is the name's only address. partly_here: it has this server's address and others too, so some visitors reach another server. points_elsewhere: it has addresses, none of them this server's. no_record: it has no A or AAAA record (the name does not exist, or has no address record). not_checked: a lookup did not answer in time or failed, so the panel cannot tell; problem says which."`
	Addresses []string `json:"addresses" doc:"The name's A and AAAA addresses as this server's resolver gave them, IPv4 first, at most 16. Empty when it has none. With not_checked, those the lookups that answered gave."`
	Problem   string   `json:"problem,omitempty" enum:"timeout,failed" doc:"With not_checked only. timeout: a lookup did not answer within the check's few seconds. failed: DNS answered with an error (such as SERVFAIL or REFUSED), or the resolver could not be asked."`
	PointTo   string   `json:"point_to,omitempty" doc:"Set on a name server of the second name server only: the address it was compared with instead of this server's."`
	Technical string   `json:"technical,omitempty" doc:"With not_checked only: each failed lookup in the resolver's own words, for Technical details. The resolver's address is named to an admin's own session only."`
}

type websiteDNSCheckOutput struct{ Body WebsiteDNSCheck }

// What a refused check says. The page offers the check only while the
// panel has a public address, so dnsCheckNoAddress reaches an API client
// or an old page.
const (
	dnsCheckNoAddress  = "This server's public address is not set, so there is nothing to compare the domain's records with. Whoever runs this server can set it."
	dnsCheckTooSoon    = "This website's domain was checked a moment ago. Wait a few seconds, then check again."
	dnsCheckStillOn    = "A check of this website's domain is still running. Wait for its answer, then check again if you need to."
	dnsCheckServerBusy = "The server is checking the domains of other websites just now. Wait a few seconds, then check again."
)

var dnsCheckNoAddressNote = errors.New("the panel's --dns-ip is not an address visitors can reach (loopback, private, unspecified or not set); on the server, as root, run install.sh again with --public-ip and the server's public address")

// dnsCheckLimiter holds the limits: the websites being checked, when each
// website checked last may be checked again, and how many checks run. The
// look before a signed zone stops has one of its own (dnsStopping), and so
// has the look at a domain's MX records (website_email_move_arrival.go).
type dnsCheckLimiter struct {
	mu      sync.Mutex
	running map[string]bool
	next    map[string]time.Time
	count   int
}

func newDNSCheckLimiter() *dnsCheckLimiter {
	return &dnsCheckLimiter{running: map[string]bool{}, next: map[string]time.Time{}}
}

// start admits a check of a website, or says why not and how long to wait.
func (l *dnsCheckLimiter) start(id string, now time.Time) (time.Duration, string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for other, at := range l.next {
		if !now.Before(at) {
			delete(l.next, other)
		}
	}
	switch {
	case l.running[id]:
		return dnsCheckLimit + dnsCheckInterval, dnsCheckStillOn, false
	case now.Before(l.next[id]):
		return l.next[id].Sub(now), dnsCheckTooSoon, false
	case l.count >= dnsCheckRunning:
		return dnsCheckInterval, dnsCheckServerBusy, false
	}
	l.running[id] = true
	l.count++
	return 0, "", true
}

// done ends a website's check; the next may start an interval later.
func (l *dnsCheckLimiter) done(id string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.running, id)
	l.count--
	l.next[id] = now.Add(dnsCheckInterval)
}

// retryAfter is a wait in whole seconds, at least one, for Retry-After.
func retryAfter(wait time.Duration) string {
	return strconv.Itoa(max(1, int(math.Ceil(wait.Seconds()))))
}

// registerDNSCheck adds the Main domain card's "Check now". It sits under
// /api/v1/websites/, so it has the website reads' admission: an admin's
// session, or a customer's for its own website only (customer_routes.go);
// another website, real or not, answers 404. It answers 409 when the panel
// has no public address to compare with or the website is partly deleted,
// and 429 with Retry-After when the website's last check is still running
// or ended less than dnsCheckInterval ago, or dnsCheckRunning checks are
// running on the server. Its OpenAPI description is the website routes'
// shared one (documentOperator); the summary and the answer's schema are its
// own.
func registerDNSCheck(a huma.API, o Options) {
	limits := newDNSCheckLimiter()
	lookup := dnsLookup
	huma.Register(a, huma.Operation{OperationID: "check-website-dns", Method: http.MethodGet, Path: "/api/v1/websites/sites/{account_id}/dns-check", SkipValidateParams: true,
		Summary: "What DNS says now about a website's domain, its www and, while its zone is hosted here, its name servers and its DS records"},
		func(ctx context.Context, in *websiteInput) (*websiteDNSCheckOutput, error) {
			site, _, err := findWebsite(ctx, o, in.AccountID)
			if err != nil {
				return nil, err
			}
			pointTo := websitePointTo(o.ServerAddress)
			switch {
			case site.State == partlyDeleted:
				return nil, huma.Error409Conflict(websitePartly)
			case pointTo == nil:
				return nil, huma.Error409Conflict(dnsCheckNoAddress, dnsCheckNoAddressNote)
			}
			wait, why, ok := limits.start(site.AccountID, dnsCheckNow())
			if !ok {
				return nil, huma.ErrorWithHeaders(huma.Error429TooManyRequests(why), http.Header{"Retry-After": {retryAfter(wait)}})
			}
			defer func() { limits.done(site.AccountID, dnsCheckNow()) }()
			checkCtx, cancel := context.WithTimeout(ctx, dnsCheckLimit)
			defer cancel()
			admin := mayNameOthers(ctx)
			var servers *WebsiteDNSNameServers
			var ds *WebsiteDNSDS
			var wg sync.WaitGroup
			wg.Go(func() {
				zone := checkedZone(checkCtx, o, site.AccountID)
				if expected := zoneNameServers(zone); len(expected) > 0 {
					wg.Go(func() { ds = checkDS(checkCtx, lookup, site.Domain, zoneDNSKeys(zone), admin) })
					servers = checkNameServers(checkCtx, lookup, site.Domain, expected, *pointTo, o.SecondNameServerAt, admin)
				}
			})
			names := checkDNSNames(checkCtx, lookup, dnsCheckNames(site), []string{"A", "AAAA"}, *pointTo, admin)
			wg.Wait()
			return &websiteDNSCheckOutput{Body: WebsiteDNSCheck{CheckedAt: dnsCheckNow().UTC().Format(time.RFC3339), PointTo: *pointTo, Names: names, NameServers: servers, DS: ds}}, nil
		})
}

// checkedZone is the zone this server hosts for the website, or an empty one
// when it hosts none, or when the account service or PowerDNS did not say
// within the check's time: the check of the website's addresses stands
// without it.
func checkedZone(ctx context.Context, o Options, accountID string) hostaccounts.DNSZone {
	service, ok := o.Accounts.(hostaccounts.DNSService)
	if !ok {
		return hostaccounts.DNSZone{}
	}
	zone, err := service.DNSZone(ctx, accountID)
	if err != nil || !zone.Hosted {
		return hostaccounts.DNSZone{}
	}
	return zone
}

// zoneNameServers are a zone's name servers, as the zone itself names them:
// the panel's options may have changed since it was made.
func zoneNameServers(zone hostaccounts.DNSZone) []string {
	for _, set := range zone.RecordSets {
		if set.Name == "@" && set.Type == "NS" {
			names := dnsNameServerNames(set.Values)
			return names[:min(len(names), dnsCheckAddresses)]
		}
	}
	return nil
}

// dnsNameServerNames puts name servers in one form, to compare and to show:
// lowercase, without the final dot, sorted, each once.
func dnsNameServerNames(names []string) []string {
	out := []string{}
	for _, n := range names {
		if n = strings.ToLower(strings.TrimSuffix(n, ".")); n != "" {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// checkNameServers asks which name servers the domain has, and where each
// expected one's own A record leads, all at once. LookupNS may give names
// beside an error (one it could not read): they are listed, and the state
// stays not_checked. A resolver mostly answers with the NS records the
// domain's current name servers give, not with the registrar's own list. So
// a registrar still pointing elsewhere shows as that, but one that names
// only one of the zone's servers can read as points_here, since that server
// answers with the whole zone's.
func checkNameServers(ctx context.Context, lookup DNSLookup, domain string, expected []string, pointTo WebsitePointTo, second NameServerAt, admin bool) *WebsiteDNSNameServers {
	out := &WebsiteDNSNameServers{Expected: expected, Addresses: []WebsiteDNSName{}}
	var wg sync.WaitGroup
	if pointTo.Type == "A" {
		wg.Go(func() { out.Addresses = checkDNSNames(ctx, lookup, expected, []string{"A"}, pointTo, admin) })
	}
	// The second name server's name has to lead to that server, not here.
	var there []WebsiteDNSName
	at := slices.Index(expected, second.Name)
	if pointTo.Type == "A" && at >= 0 {
		wg.Go(func() {
			there = checkDNSNames(ctx, lookup, []string{second.Name}, []string{"A"}, *websitePointTo(second.Address), admin)
		})
	}
	records, err := lookup.LookupNS(ctx, domain+".")
	wg.Wait()
	if there != nil {
		there[0].PointTo = second.Address
		out.Addresses[at] = there[0]
	}
	names := make([]string, 0, len(records))
	for _, r := range records {
		names = append(names, r.Host)
	}
	found := dnsNameServerNames(names)
	out.Found = found[:min(len(found), dnsCheckAddresses)]
	ours := func(n string) bool { return slices.Contains(expected, n) }
	switch why := dnsProblem(err); {
	case why != "":
		out.State, out.Problem, out.Technical = dnsNotChecked, why, "NS record: "+dnsErrorText(err, admin)
	case len(found) == 0:
		out.State = dnsNoRecord
	case slices.Equal(found, expected):
		out.State = dnsPointsHere
	case slices.ContainsFunc(found, ours):
		out.State = dnsPartlyHere
	default:
		out.State = dnsPointsElsewhere
	}
	return out
}

// dnsCheckNames are the names the Main domain's card lists: the domain, and
// www.<domain> when that is one of the website's own domains.
func dnsCheckNames(site Website) []string {
	names := []string{site.Domain}
	www := "www." + site.Domain
	if !strings.HasPrefix(site.Domain, "www.") && slices.ContainsFunc(site.Aliases, func(d WebsiteDomain) bool { return d.Name == www }) {
		names = append(names, www)
	}
	return names
}

type dnsAnswer struct {
	addrs []netip.Addr
	err   error
}

// dnsNetworks is LookupNetIP's word for each record type.
var dnsNetworks = map[string]string{"A": "ip4", "AAAA": "ip6"}

// checkDNSNames asks for each name's records of the kinds given (A, AAAA)
// at once, and says what each name's answers mean against this server's
// address. A name is asked as rooted (a final dot), so the resolver's search
// domains are never added to it. admin: the answer may name the resolver.
func checkDNSNames(ctx context.Context, lookup DNSLookup, names, kinds []string, pointTo WebsitePointTo, admin bool) []WebsiteDNSName {
	answers := make([][]dnsAnswer, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		answers[i] = make([]dnsAnswer, len(kinds))
		for j, kind := range kinds {
			wg.Go(func() {
				addrs, err := lookup.LookupNetIP(ctx, dnsNetworks[kind], name+".")
				answers[i][j] = dnsAnswer{addrs: addrs, err: err}
			})
		}
	}
	wg.Wait()
	ours, _ := netip.ParseAddr(pointTo.Address)
	out := make([]WebsiteDNSName, 0, len(names))
	for i, name := range names {
		var found []netip.Addr
		var problems []string
		problem := ""
		for j, a := range answers[i] {
			switch why := dnsProblem(a.err); why {
			case "":
				for _, addr := range a.addrs {
					found = append(found, addr.Unmap())
				}
			default:
				if problem != dnsTimeout {
					problem = why
				}
				problems = append(problems, kinds[j]+" record: "+dnsErrorText(a.err, admin))
			}
		}
		slices.SortFunc(found, func(x, y netip.Addr) int { return x.Compare(y) })
		found = slices.Compact(found)
		entry := WebsiteDNSName{Name: name, Addresses: []string{}}
		for _, addr := range found[:min(len(found), dnsCheckAddresses)] {
			entry.Addresses = append(entry.Addresses, addr.String())
		}
		here := slices.Contains(found, ours)
		switch {
		case problem != "":
			entry.State, entry.Problem, entry.Technical = dnsNotChecked, problem, strings.Join(problems, "; ")
		case len(found) == 0:
			entry.State = dnsNoRecord
		case here && len(found) == 1:
			entry.State = dnsPointsHere
		case here:
			entry.State = dnsPartlyHere
		default:
			entry.State = dnsPointsElsewhere
		}
		out = append(out, entry)
	}
	return out
}

// dnsProblem says why a lookup gave no answer to go on: "" for an answer
// (records, or none: NXDOMAIN and a name without that record type are the
// same to the page), timeout, or failed.
func dnsProblem(err error) string {
	var dnsErr *net.DNSError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		return ""
	case errors.Is(err, context.DeadlineExceeded) || (dnsErr != nil && dnsErr.IsTimeout):
		return dnsTimeout
	default:
		return dnsFailed
	}
}

// dnsErrorText is a failed lookup for Technical details. A customer's
// answer leaves out which resolver this server asked: only a DNS error
// names it.
func dnsErrorText(err error, admin bool) string {
	var dnsErr *net.DNSError
	if !admin && errors.As(err, &dnsErr) {
		return "lookup " + dnsErr.Name + ": " + dnsErr.Err
	}
	return err.Error()
}
