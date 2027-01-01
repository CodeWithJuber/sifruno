package api

import (
	"context"
	"math"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"sifruno/internal/siteuse"
)

// A website's CPU and memory use, on its page. The panel reads the account's
// cgroup itself (internal/siteuse), so the account service is asked only
// whose website it is. Numbers and times only: no process names or commands.

// WebsiteResourceUse is what the panel measured for one website.
type WebsiteResourceUse struct {
	Available  bool             `json:"available" doc:"False on a server without cgroup v2, where nothing is measured."`
	ServerTime string           `json:"server_time" doc:"When this answer was made, RFC 3339: where the charts end."`
	Now        *ResourceReading `json:"now,omitempty" doc:"The last reading, at most three minutes old; left out when there is none."`
	// The limits in force, from the account service; left out when it
	// reports none.
	CPULimitPercent  int            `json:"cpu_limit_percent,omitempty" doc:"100 is one CPU. Left out when no limit is reported."`
	MemoryLimitBytes uint64         `json:"memory_limit_bytes,omitempty" doc:"The limit counts file cache too. Left out when no limit is reported."`
	ProcessLimit     int            `json:"process_limit,omitempty"`
	Day              ResourceSeries `json:"day" doc:"The last 24 hours in 5-minute steps."`
	Week             ResourceSeries `json:"week" doc:"The last 7 days in hourly steps."`
}

// ResourceReading is one reading, at most a minute's worth.
type ResourceReading struct {
	At          string   `json:"at" doc:"RFC 3339."`
	Running     bool     `json:"running" doc:"False when nothing of the website runs."`
	CPUPercent  *float64 `json:"cpu_percent,omitempty" doc:"The average since the reading before, 100 for one CPU. Left out for the first reading after the panel starts."`
	MemoryBytes uint64   `json:"memory_bytes" doc:"Without file cache, which the server gives back when the website needs the room."`
	CacheBytes  uint64   `json:"cache_bytes"`
	Processes   uint64   `json:"processes" doc:"Processes and threads."`
	HeldBack    bool     `json:"held_back" doc:"The CPU limit held the website back since the reading before."`
}

// ResourceSeries is a day or a week. A step with no point was not measured.
type ResourceSeries struct {
	StepSeconds     int             `json:"step_seconds"`
	Points          []ResourcePoint `json:"points" nullable:"false" maxItems:"288"`
	HeldBackSeconds int             `json:"held_back_seconds" doc:"Time in which the CPU limit held the website back."`
	OOMKills        int             `json:"oom_kills" doc:"Processes the server stopped because the website was at its memory limit."`
	ServerOOMKills  int             `json:"server_oom_kills" doc:"Processes of the website stopped because the server itself ran out of memory."`
}

// ResourcePoint is one step.
type ResourcePoint struct {
	Start              string   `json:"start" doc:"RFC 3339."`
	CPUPercentAverage  *float64 `json:"cpu_percent_average,omitempty"`
	CPUPercentHighest  *float64 `json:"cpu_percent_highest,omitempty"`
	MemoryBytesAverage uint64   `json:"memory_bytes_average"`
	MemoryBytesHighest uint64   `json:"memory_bytes_highest"`
	HeldBackSeconds    int      `json:"held_back_seconds"`
	OOMKills           int      `json:"oom_kills"`
	ServerOOMKills     int      `json:"server_oom_kills"`
}

// WebsiteAtLimit marks a website in the list, so an admin sees which one is
// at its limit without opening each.
type WebsiteAtLimit struct {
	CPU          bool `json:"cpu" doc:"Held back by its CPU limit within the last hour."`
	Memory       bool `json:"memory" doc:"A process was stopped at its memory limit within the last hour."`
	ServerMemory bool `json:"server_memory" doc:"A process was stopped within the last hour because the server ran out of memory."`
}

type websiteResourceUseOutput struct{ Body WebsiteResourceUse }

const resourceUseMissing = "This panel does not measure CPU and memory use. The website is not affected. Ask whoever runs this server to restart the Sifruno panel, then reload the page."

func registerResourceUse(a huma.API, o Options) {
	op := huma.Operation{OperationID: "get-website-resource-use", Method: http.MethodGet, Path: "/api/v1/websites/sites/{account_id}/resource-use", SkipValidateParams: true}
	huma.Register(a, op, func(ctx context.Context, in *websiteInput) (*websiteResourceUseOutput, error) {
		site, account, err := findWebsite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if site.State == partlyDeleted {
			return nil, huma.Error409Conflict(websitePartly)
		}
		if o.ResourceUse == nil {
			return nil, huma.Error503ServiceUnavailable(resourceUseMissing)
		}
		u := o.ResourceUse.Use(account.ID)
		out := WebsiteResourceUse{Available: u.Available, ServerTime: u.At.UTC().Format(time.RFC3339), Day: resourceSeries(u.Day), Week: resourceSeries(u.Week)}
		if l := account.Limits; l.CPUPercent > 0 {
			out.CPULimitPercent = l.CPUPercent
		}
		if l := account.Limits; l.MemoryMiB > 0 {
			out.MemoryLimitBytes = uint64(l.MemoryMiB) << 20
		}
		out.ProcessLimit = account.Limits.Processes
		if r := u.Now; r != nil {
			out.Now = &ResourceReading{At: r.At.UTC().Format(time.RFC3339), Running: r.Running, CPUPercent: tenths(r.CPUPercent), MemoryBytes: r.Memory, CacheBytes: r.Cache, Processes: r.Processes, HeldBack: r.HeldBack}
		}
		return &websiteResourceUseOutput{Body: out}, nil
	})
}

func seconds(d time.Duration) int { return int(d.Round(time.Second) / time.Second) }

func tenths(v *float64) *float64 {
	if v == nil {
		return nil
	}
	return new(math.Round(*v*10) / 10)
}

func resourceSeries(s siteuse.Series) ResourceSeries {
	out := ResourceSeries{StepSeconds: int(s.Step / time.Second), Points: make([]ResourcePoint, 0, len(s.Points)), HeldBackSeconds: seconds(s.HeldBack), OOMKills: s.OOMKills, ServerOOMKills: s.ServerOOMKills}
	for _, p := range s.Points {
		out.Points = append(out.Points, ResourcePoint{Start: p.Start.Format(time.RFC3339), CPUPercentAverage: tenths(p.CPUAverage), CPUPercentHighest: tenths(p.CPUHighest),
			MemoryBytesAverage: p.MemoryAverage, MemoryBytesHighest: p.MemoryHighest, HeldBackSeconds: seconds(p.HeldBack), OOMKills: p.OOMKills, ServerOOMKills: p.ServerOOMKills})
	}
	return out
}
