// Package dnssecond asks a second name server (install.sh --dns-second),
// over DNS, whether it answers with the same copy of each zone as this
// server: the SOA serial of one against the other's. It changes nothing.
package dnssecond

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// The states of a second name server.
const (
	InStep   = "in_step"
	Behind   = "behind"
	NoAnswer = "no_answer"
)

const (
	// catalog is the zone that carries the list of zones to the second
	// server (internal/hostaccounts/dns_second.go). A second server that
	// does not answer for it has no list.
	catalog = "catalog.sifruno.invalid."

	// keep is how long one reading answers for every page that shows it.
	keep = 30 * time.Second
	// A question is asked tries times, so one lost packet says nothing.
	tries    = 3
	wait     = 2 * time.Second
	overall  = 20 * time.Second
	parallel = 8
)

// Reading is one reading of the second name server.
type Reading struct {
	Address string `json:"address"`
	State   string `json:"state" enum:"in_step,behind,no_answer"`
	// Zones is how many zones this server hosts for its websites.
	Zones int `json:"zones"`
	// Behind names the domains whose zone the second server answers with
	// another serial, does not answer, or still answers though this server
	// no longer hosts it.
	Behind []string `json:"behind" nullable:"false"`
	// Listed is false while the second server has no list of zones.
	Listed    bool      `json:"listed"`
	CheckedAt time.Time `json:"checked_at"`
}

// Checker reads the second server's state. Domains lists the domains of the
// server's websites; a zone is one of those.
type Checker struct {
	address string
	domains func(context.Context) ([]string, error)
	// The two servers asked, as host:port.
	local, second string

	mu   sync.Mutex
	last Reading
}

// New is a checker of the second server at address.
func New(address string, domains func(context.Context) ([]string, error)) *Checker {
	return &Checker{address: address, domains: domains, local: "127.0.0.1:53", second: net.JoinHostPort(address, "53")}
}

// Status is the last reading, taken anew when it is older than 30 seconds.
// It fails only when this server itself cannot be read.
func (c *Checker) Status(ctx context.Context) (Reading, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.last.CheckedAt.IsZero() && time.Since(c.last.CheckedAt) < keep {
		return c.last, nil
	}
	// A reader who goes away does not cut short the reading others wait for.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), overall)
	defer cancel()
	status, err := c.read(ctx)
	if err != nil {
		return Reading{}, err
	}
	c.last = status
	return status, nil
}

func (c *Checker) read(ctx context.Context) (Reading, error) {
	status := Reading{Address: c.address, State: InStep, Behind: []string{}}
	domains, err := c.domains(ctx)
	if err != nil {
		return Reading{}, err
	}
	// Asked first: a server that does not answer is asked nothing more.
	listed, err := c.ask(ctx, c.second, catalog)
	if err != nil {
		status.State, status.CheckedAt = NoAnswer, time.Now().UTC()
		return status, nil
	}
	status.Listed = listed != 0

	var (
		mu     sync.Mutex
		group  sync.WaitGroup
		failed error
		lost   int
		asked  int
	)
	turns := make(chan struct{}, parallel)
	for _, domain := range domains {
		group.Add(1)
		turns <- struct{}{}
		go func() {
			defer func() { <-turns; group.Done() }()
			zone := dns.Fqdn(strings.ToLower(domain))
			here, err := c.ask(ctx, c.local, zone)
			var there uint32
			var lostThere error
			if err == nil {
				there, lostThere = c.ask(ctx, c.second, zone)
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				failed = err
				return
			case here != 0:
				status.Zones++
			}
			asked++
			if lostThere != nil {
				lost++
			}
			// 0 is "not answered": a zone this server does not host must
			// not be answered there either.
			if here != there || lostThere != nil && here != 0 {
				status.Behind = append(status.Behind, domain)
			}
		}()
	}
	group.Wait()
	if failed != nil {
		return Reading{}, failed
	}
	switch {
	case asked > 0 && lost == asked:
		status.State, status.Behind = NoAnswer, []string{}
	case len(status.Behind) > 0 || !status.Listed:
		status.State = Behind
		slices.Sort(status.Behind)
	}
	status.CheckedAt = time.Now().UTC()
	return status, nil
}

var errNoAnswer = errors.New("no answer")

// ask is the SOA serial server answers for zone, as its own zone; 0 when it
// answers and does not host that zone, and errNoAnswer when it says nothing.
func (c *Checker) ask(ctx context.Context, server, zone string) (uint32, error) {
	question := new(dns.Msg)
	question.SetQuestion(zone, dns.TypeSOA)
	question.RecursionDesired = false
	for range tries {
		one, cancel := context.WithTimeout(ctx, wait)
		answer, _, err := (&dns.Client{Net: "udp"}).ExchangeContext(one, question, server)
		cancel()
		if err != nil {
			continue
		}
		if !answer.Authoritative {
			return 0, nil
		}
		for _, record := range answer.Answer {
			if soa, ok := record.(*dns.SOA); ok && strings.EqualFold(soa.Hdr.Name, zone) {
				return soa.Serial, nil
			}
		}
		return 0, nil
	}
	return 0, errNoAnswer
}
