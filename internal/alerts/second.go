package alerts

import (
	"context"
	"fmt"
	"strings"
	"time"

	"sifruno/internal/dnssecond"
)

// SecondNameServer reads the second name server's state (dnssecond.Checker).
type SecondNameServer interface {
	Status(context.Context) (dnssecond.Reading, error)
}

// SecondNameServerCheck finds a second name server that does not answer or
// stays behind. It reports only what two checks in a row found, so a change
// on its way, a restart or lost packets say nothing.
type SecondNameServerCheck struct {
	Server SecondNameServer
	// seen is what the last check found wrong.
	seen map[string]bool
}

func (*SecondNameServerCheck) Kind() string { return KindSecondNameServer }

func (c *SecondNameServerCheck) Run(ctx context.Context, _ time.Time) ([]Finding, error) {
	status, err := c.Server.Status(ctx)
	if err != nil {
		c.seen = nil
		return nil, ErrUnavailable
	}
	if status.State == dnssecond.InStep {
		c.seen = nil
		return nil, nil
	}
	// What is wrong now: the state, or each zone that is behind. Only what
	// the last check found too is reported, so that two different zones,
	// each on its way, say nothing.
	wrong := status.Behind
	if status.State == dnssecond.NoAnswer || len(wrong) == 0 {
		wrong = []string{"(" + status.State + ")"}
	}
	still, seen := []string{}, map[string]bool{}
	for _, what := range wrong {
		seen[what] = true
		if c.seen[what] {
			still = append(still, what)
		}
	}
	c.seen = seen
	if len(still) == 0 {
		return nil, ErrUnavailable
	}
	if len(status.Behind) > 0 {
		status.Behind = still
	}
	f := Finding{Key: KindSecondNameServer + ":" + status.State, Kind: KindSecondNameServer}
	switch {
	case status.State == dnssecond.NoAnswer:
		f.Title = "The second name server does not answer"
		f.Detail = fmt.Sprintf("%s does not answer DNS. Only this server answers for your domains. Check that the second server runs and that UDP and TCP port 53 reach it.", status.Address)
	case len(status.Behind) == 0:
		f.Title = "The second name server has no zones"
		f.Detail = fmt.Sprintf("%s answers but has not received the list of zones. Run nameserver.sh there again, and check that TCP port 53 of this server can be reached from it.", status.Address)
	default:
		named := status.Behind
		more := ""
		if len(named) > 5 {
			named, more = named[:5], fmt.Sprintf(" and %d more", len(status.Behind)-5)
		}
		f.Title = fmt.Sprintf("The second name server is behind on %d %s", len(status.Behind), plural(len(status.Behind), "website", "websites"))
		f.Detail = fmt.Sprintf("%s does not have the current zone of %s%s. It may answer with old records. Run journalctl -u pdns on both servers to see why, and check that both clocks are synchronized.", status.Address, strings.Join(named, ", "), more)
	}
	return []Finding{f}, nil
}
