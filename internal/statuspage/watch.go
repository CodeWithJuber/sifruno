package statuspage

import (
	"context"
	"io"
	"net"
	"net/http"
	"slices"
	"time"

	"sifruno/internal/alerts"
	"sifruno/internal/serverinfo"
)

// The groups a visitor knows. What is behind them is never on the page.
const (
	GroupWebsites  = "websites"
	GroupEmail     = "email"
	GroupDatabases = "databases"
	GroupDNS       = "dns"
	GroupPanel     = "panel"
)

// The states of a group. A reading that failed, is missing or is old is
// StateUnknown, never StateWorks.
const (
	StateWorks   = "works"
	StateProblem = "problem"
	StateUnknown = "unknown"
)

const (
	// lookEvery is how often Run looks at the services while the page is on.
	lookEvery = 30 * time.Second
	// readingLasts is how long a reading counts. Then every group is unknown.
	readingLasts = 3 * time.Minute
	// startingLasts is how long a service may take to start, or a web server
	// that runs may go without an answer, before that is a problem: one that
	// fails and is started again over and over never runs, and its list entry
	// says "pending" each time.
	startingLasts = 2 * time.Minute
	// answerWait is how long the web server may take to answer.
	answerWait = 5 * time.Second
)

// Group is one line of the page: the service kinds of internal/alerts whose
// units it stands on.
type Group struct {
	ID    string
	Units []string
}

// Offered is the groups of a server that offers these services. The control
// panel is always one: whoever reads the page was answered by it.
func Offered(websites, email, dns, helper bool) []Group {
	var groups []Group
	if websites {
		groups = append(groups, Group{GroupWebsites, alerts.ServiceUnits(alerts.KindWebService)})
	}
	if email {
		groups = append(groups, Group{GroupEmail, alerts.ServiceUnits(alerts.KindMailService)})
	}
	if websites {
		groups = append(groups, Group{GroupDatabases, alerts.ServiceUnits(alerts.KindDatabaseService)})
	}
	if dns {
		groups = append(groups, Group{GroupDNS, alerts.ServiceUnits(alerts.KindDNSService)})
	}
	panel := Group{ID: GroupPanel}
	if helper {
		panel.Units = alerts.ServiceUnits(alerts.KindBrokerService)
	}
	return append(groups, panel)
}

// GroupState is one group as the page shows it.
type GroupState struct {
	ID    string `json:"id"`
	State string `json:"state"`
	// Since is when the panel saw the group come to this state; zero when it
	// was so at the panel's first look.
	Since time.Time `json:"since,omitzero"`
}

// reading is what Run keeps of one group between looks.
type reading struct {
	GroupState
	// known and knownSince are the last state that was not unknown, so that
	// one missed reading does not make an old problem a new one.
	known      string
	knownSince time.Time
	// starting is when the services were first seen starting, or running
	// without an answer.
	starting time.Time
}

// next is the reading after one more look at now.
func (r reading) next(seen string, now time.Time) reading {
	if seen == "pending" {
		if r.starting.IsZero() {
			r.starting = now
		}
		seen = StateUnknown
		if now.Sub(r.starting) >= startingLasts {
			seen = StateProblem
		}
	} else if seen != StateUnknown {
		r.starting = time.Time{}
	}
	switch {
	case seen == r.State:
		return r
	case seen == StateUnknown:
		if r.State != "" {
			r.Since = now
		}
	case seen == r.known:
		r.Since = r.knownSince
	case r.known == "":
		// So at the first look that could tell: nobody saw it begin.
		r.Since = time.Time{}
	default:
		r.Since = now
	}
	r.State = seen
	if seen != StateUnknown {
		r.known, r.knownSince = seen, r.Since
	}
	return r
}

// unitState is the state of a group's units in the panel's list of services:
// StateWorks, StateProblem, StateUnknown, or "pending" while one starts.
func unitState(units []string, list serverinfo.Services) string {
	if len(units) == 0 {
		return StateWorks
	}
	if !list.Available || list.Manager != "systemd" {
		return StateUnknown
	}
	state := StateUnknown
	for _, item := range list.Items {
		if !slices.Contains(units, item.Name) {
			continue
		}
		switch item.Status {
		case "running":
			return StateWorks
		case "pending":
			state = "pending"
		case "stopped":
			if state == StateUnknown {
				state = StateProblem
			}
		}
	}
	return state
}

// Answers asks the web server at address for a page, whichever it has, and
// reports whether it answered at all: an error page is an answer too. The
// name asked for belongs to no website, so no website's code runs.
func Answers(address string) func(context.Context) bool {
	client := &http.Client{
		Timeout: answerWait,
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: answerWait}).DialContext(ctx, network, address)
			},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(ctx context.Context) bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://status-page.invalid/", nil)
		if err != nil {
			return false
		}
		req.Header.Set("User-Agent", "Sifruno status page")
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		return true
	}
}

// Run looks at the services every lookEvery while the page is on, and at
// once when it is turned on, until ctx ends. While the page is off it reads
// nothing.
func (p *Page) Run(ctx context.Context) {
	tick := time.NewTicker(lookEvery)
	defer tick.Stop()
	for {
		p.Look(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-p.wake:
		}
	}
}

// Look takes one reading of every group, unless the page is off.
func (p *Page) Look(ctx context.Context) {
	p.mu.Lock()
	on, turn := p.record.Enabled, p.turn
	p.mu.Unlock()
	if !on {
		return
	}
	var list serverinfo.Services
	if p.config.Monitor != nil {
		list = p.config.Monitor.Services()
	}
	seen := make([]string, len(p.config.Groups))
	for i, group := range p.config.Groups {
		seen[i] = unitState(group.Units, list)
		// A web server that runs but does not answer is as one that starts:
		// not known at first, and a problem when that goes on.
		if group.ID == GroupWebsites && seen[i] == StateWorks {
			if p.config.WebAnswers == nil {
				seen[i] = StateUnknown
			} else if !p.config.WebAnswers(ctx) {
				seen[i] = "pending"
			}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// Turned off, or off and on again, while this was looking.
	if p.turn != turn || ctx.Err() != nil {
		return
	}
	now := p.config.Now()
	for i := range seen {
		p.readings[i] = p.readings[i].next(seen[i], now)
	}
	p.looked = now
}
