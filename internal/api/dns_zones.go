package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"sifruno/internal/hostaccounts"
)

// The server panel's DNS page: every website's zone in one list. It only
// reads, with the same broker read a website's own page uses
// (website_dns.go), one website at a time; a change is made on the
// website's own page. Admins only (customer_routes.go), and an API token is
// refused as for one zone (tokenRefusedDNS).

const (
	dnsZonesRoute = "/api/v1/websites/dns-zones"
	// dnsZonesAtOnce zones are read at the same time, and all of them
	// within dnsZonesWait: a website not read by then is answered as such.
	dnsZonesAtOnce = 8
)

// dnsZonesWait is a variable so that a test need not wait for it.
var dnsZonesWait = 20 * time.Second

// DNSZoneList is every website's zone and what a new zone would use.
type DNSZoneList struct {
	Available   bool          `json:"available" doc:"This server hosts DNS (PowerDNS installed with install.sh --dns). Also true while there is no website to ask about, or while no answer said otherwise."`
	Nameservers []string      `json:"nameservers" nullable:"false" doc:"The name servers a new zone names, from the panel's --dns-ns1 and --dns-ns2."`
	Address     string        `json:"address" doc:"The address a new zone's A records point at, from the panel's --dns-ip."`
	Second      *NameServerAt `json:"second,omitempty" doc:"The second name server's name and the address it leads to, on a server that has one."`
	Ready       bool          `json:"ready" doc:"The name servers and address can make a zone; when false, not_ready says why."`
	NotReady    string        `json:"not_ready,omitempty"`
	Zones       []DNSZoneLine `json:"zones" nullable:"false" doc:"One entry for each website, in the order of their domains."`
}

// DNSZoneLine is one website's zone in the list.
type DNSZoneLine struct {
	AccountID string `json:"account_id"`
	Domain    string `json:"domain"`
	State     string `json:"state" enum:"hosted,none,not_read" doc:"hosted: this server hosts the domain's zone. none: it does not. not_read: the DNS server or the Panel helper did not say."`
	Records   int    `json:"records" doc:"How many record sets the zone holds; 0 unless it is hosted."`
	Signed    bool   `json:"signed" doc:"The zone is signed with DNSSEC."`
	Needs     string `json:"needs,omitempty" enum:"name_servers,name_server_address" doc:"What in the zone does not match this server's two name servers. name_servers: it names others. name_server_address: one of them lies in the zone and has no address there, or another one."`
}

type dnsZoneListOutput struct{ Body DNSZoneList }

func registerDNSZones(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "list-dns-zones", Method: http.MethodGet, Path: dnsZonesRoute,
		Summary:     "List every website's DNS zone",
		Description: "For each website, whether this server hosts its domain's zone, how many record sets it holds, whether it is signed, and whether it names this server's two name servers. Nothing is changed.",
	}, func(ctx context.Context, _ *struct{}) (*dnsZoneListOutput, error) {
		// The second lock: the customer table already refuses anyone else.
		if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
			return nil, huma.Error403Forbidden("Only an admin sees every website's DNS.")
		}
		sites, err := listWebsites(ctx, o)
		if err != nil {
			return nil, err
		}
		service, ok := o.Accounts.(hostaccounts.DNSService)
		if !ok {
			return nil, huma.Error503ServiceUnavailable(dnsNotSetUp, dnsNotSetUpNote)
		}
		// What a delete left over has no account, and so no zone: an
		// account is not deleted while its zone is hosted.
		sites = slices.DeleteFunc(sites, func(s Website) bool { return s.State == partlyDeleted })
		slices.SortFunc(sites, func(a, b Website) int { return strings.Compare(a.Domain, b.Domain) })
		notReady := dnsReadiness(o.DNSNameservers, o.ServerAddress)
		body := DNSZoneList{Nameservers: append([]string{}, o.DNSNameservers...), Address: o.ServerAddress, Ready: notReady == "", NotReady: notReady}
		if second := o.SecondNameServerAt; second.Address != "" {
			body.Second = &second
		}
		body.Zones, body.Available = readDNSZones(ctx, service, sites, body)
		return &dnsZoneListOutput{Body: body}, nil
	})
}

// readDNSZones reads the websites' zones, dnsZonesAtOnce at a time. One
// that does not answer leaves the others as they are. available is false
// only when the Panel helper said that this server has no DNS hosting.
func readDNSZones(ctx context.Context, service hostaccounts.DNSService, sites []Website, panel DNSZoneList) (zones []DNSZoneLine, available bool) {
	ctx, cancel := context.WithTimeout(ctx, dnsZonesWait)
	defer cancel()
	zones = make([]DNSZoneLine, len(sites))
	off := make([]bool, len(sites))
	failed := make([]error, len(sites))
	next := make(chan int)
	var readers sync.WaitGroup
	for range min(dnsZonesAtOnce, len(sites)) {
		readers.Go(func() {
			for i := range next {
				zones[i] = DNSZoneLine{AccountID: sites[i].AccountID, Domain: sites[i].Domain, State: "not_read"}
				if failed[i] = ctx.Err(); failed[i] != nil {
					continue
				}
				z, err := service.DNSZone(ctx, sites[i].AccountID)
				switch {
				case err != nil:
					failed[i] = err
				case z.Unanswered:
					failed[i] = hostaccounts.ErrUnavailable
				case !z.Available:
					zones[i].State, off[i] = "none", true
				case !z.Hosted:
					zones[i].State = "none"
				default:
					zones[i].State, zones[i].Records, zones[i].Signed = "hosted", len(z.RecordSets), z.Signed
					zones[i].Needs = dnsZoneNeeds(z, panel)
				}
			}
		})
	}
	for i := range sites {
		next <- i
	}
	close(next)
	readers.Wait()
	// Once for the list, not once for each website: a silent DNS server
	// fails them all in the same way.
	if failed = slices.DeleteFunc(failed, func(err error) bool { return err == nil }); len(failed) > 0 && !errors.Is(ctx.Err(), context.Canceled) {
		log.Printf("DNS zones: %d of %d websites not read: %v", len(failed), len(sites), failed[0])
	}
	return zones, !slices.Contains(off, true)
}

// dnsZoneNeeds says what in a hosted zone does not match the panel's two
// name servers, by the rule a website's own page offers the repair by
// (nameserverRepair in web/src/lib/website-dns-api.ts); "" when nothing
// does, or while the panel has no two name servers and address of its own.
func dnsZoneNeeds(z hostaccounts.DNSZone, panel DNSZoneList) string {
	if !panel.Ready {
		return ""
	}
	named := []string{}
	addresses := map[string][]string{}
	for _, set := range z.RecordSets {
		switch {
		case set.Type == "NS" && set.Name == "@":
			for _, v := range set.Values {
				named = append(named, strings.ToLower(strings.TrimSuffix(v, ".")))
			}
		case set.Type == "A":
			addresses[set.Name] = set.Values
		}
	}
	slices.Sort(named)
	if named = slices.Compact(named); len(named) != len(panel.Nameservers) || slices.ContainsFunc(panel.Nameservers, func(ns string) bool { return !slices.Contains(named, ns) }) {
		return "name_servers"
	}
	for _, ns := range panel.Nameservers {
		name, inside := strings.CutSuffix(ns, "."+z.Domain)
		if ns == z.Domain {
			name, inside = "@", true
		}
		if !inside {
			continue
		}
		want := panel.Address
		if panel.Second != nil && panel.Second.Name == ns {
			want = panel.Second.Address
		}
		if values := addresses[name]; len(values) == 0 || slices.ContainsFunc(values, func(v string) bool { return v != want }) {
			return "name_server_address"
		}
	}
	return ""
}
