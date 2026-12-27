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
	overall  = 60 * time.Second
	parallel = 64
	// A signed zone's signatures are renewed each week and run at least a
	// week more. A copy whose signatures are older than this server's and
	// run out within staleWithin did not take the renewal.
	staleWithin = 6 * 24 * time.Hour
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
	// running is the reading being taken, nil when none is.
	running *taking
}

// taking is one reading on its way; done closes when it has ended.
type taking struct {
	done   chan struct{}
	status Reading
	err    error
}

// New is a checker of the second server at address.
func New(address string, domains func(context.Context) ([]string, error)) *Checker {
	return &Checker{address: address, domains: domains, local: "127.0.0.1:53", second: net.JoinHostPort(address, "53")}
}

// ErrReading says that the first reading is still being taken.
var ErrReading = errors.New("the second name server is still being compared")

// Status is the last reading, taken anew when it is older than 30 seconds.
// With many zones or a far server that takes a while: a caller whose ctx ends
// first gets the reading before it, and the new one goes on for the next.
// Otherwise it fails only when this server itself cannot be read, or the
// second answers too slowly to compare every zone.
func (c *Checker) Status(ctx context.Context) (Reading, error) {
	c.mu.Lock()
	if !c.last.CheckedAt.IsZero() && time.Since(c.last.CheckedAt) < keep {
		defer c.mu.Unlock()
		return c.last, nil
	}
	now := c.running
	if now == nil {
		now = &taking{done: make(chan struct{})}
		c.running = now
		// A reader who goes away does not cut short the reading.
		go c.take(context.WithoutCancel(ctx), now)
	}
	c.mu.Unlock()
	select {
	case <-now.done:
		return now.status, now.err
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last.CheckedAt.IsZero() {
		return Reading{}, ErrReading
	}
	return c.last, nil
}

func (c *Checker) take(ctx context.Context, now *taking) {
	ctx, cancel := context.WithTimeout(ctx, overall)
	defer cancel()
	now.status, now.err = c.read(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if now.err == nil {
		c.last = now.status
	}
	c.running = nil
	close(now.done)
}

func (c *Checker) read(ctx context.Context) (Reading, error) {
	status := Reading{Address: c.address, State: InStep, Behind: []string{}}
	domains, err := c.domains(ctx)
	if err != nil {
		return Reading{}, err
	}
	// Asked first: a server that does not answer is asked nothing more.
	listed, _, err := c.ask(ctx, c.second, catalog)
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
		// unasked counts the zones the deadline came before.
		unasked int
	)
	turns := make(chan struct{}, parallel)
	for _, domain := range domains {
		group.Add(1)
		turns <- struct{}{}
		go func() {
			defer func() { <-turns; group.Done() }()
			zone := dns.Fqdn(strings.ToLower(domain))
			here, signedHere, err := c.ask(ctx, c.local, zone)
			var there uint32
			var signedThere time.Time
			var lostThere error
			if err == nil {
				there, signedThere, lostThere = c.ask(ctx, c.second, zone)
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			// A question the deadline cut off says nothing of either server.
			case (err != nil || lostThere != nil) && ctx.Err() != nil:
				unasked++
				return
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
			stale := signedThere.Before(signedHere) && !signedThere.IsZero() && time.Until(signedThere) < staleWithin
			if here != there || lostThere != nil && here != 0 || stale {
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
	case unasked > 0:
		return Reading{}, errSlow
	}
	status.CheckedAt = time.Now().UTC()
	return status, nil
}

var (
	errNoAnswer = errors.New("no answer")
	errSlow     = errors.New("the second name server answers too slowly to compare every zone")
)

// ask is the SOA serial server answers for zone, as its own zone, and until
// when its signature of that record holds; 0 when it answers and does not
// host that zone, and errNoAnswer when it says nothing.
func (c *Checker) ask(ctx context.Context, server, zone string) (uint32, time.Time, error) {
	question := new(dns.Msg)
	question.SetQuestion(zone, dns.TypeSOA)
	question.RecursionDesired = false
	question.SetEdns0(1232, true)
	for range tries {
		one, cancel := context.WithTimeout(ctx, wait)
		answer, _, err := (&dns.Client{Net: "udp"}).ExchangeContext(one, question, server)
		cancel()
		if err != nil {
			continue
		}
		if !answer.Authoritative {
			return 0, time.Time{}, nil
		}
		var serial uint32
		var until time.Time
		for _, record := range answer.Answer {
			if !strings.EqualFold(record.Header().Name, zone) {
				continue
			}
			switch r := record.(type) {
			case *dns.SOA:
				serial = r.Serial
			case *dns.RRSIG:
				if at := time.Unix(int64(r.Expiration), 0); r.TypeCovered == dns.TypeSOA && at.After(until) {
					until = at
				}
			}
		}
		return serial, until, nil
	}
	return 0, time.Time{}, errNoAnswer
}
