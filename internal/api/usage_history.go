package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"sifruno/internal/usagedays"
)

// A website's disk use and traffic by day and by month, on its page. The
// panel writes them down itself (internal/usagedays), so the Panel helper is
// asked only whose website it is.

// WebsiteUsageHistory is what the panel wrote down for one website.
type WebsiteUsageHistory struct {
	Today  string       `json:"today" doc:"The server's date, YYYY-MM-DD: the last day there can be."`
	Since  string       `json:"since,omitempty" doc:"YYYY-MM-DD: the first day something is known of, also one before the days and months listed. Left out when nothing is known."`
	Days   []UsageDay   `json:"days" nullable:"false" maxItems:"30" doc:"The last 30 days, oldest first. A day on which the panel did not run is left out."`
	Months []UsageMonth `json:"months" nullable:"false" maxItems:"12" doc:"The last 12 months, oldest first, this one included."`
}

// UsageDay is one day.
type UsageDay struct {
	Date            string `json:"date" doc:"YYYY-MM-DD on the server's clock."`
	DiskBytes       int64  `json:"disk_bytes" doc:"At the day's last reading."`
	TrafficBytes    *int64 `json:"traffic_bytes,omitempty" doc:"Response bytes the website sent that day. Left out when it is not known."`
	Part            bool   `json:"part,omitempty" doc:"Not the whole day's: counting began during it, or had to begin again."`
	IncludesEarlier bool   `json:"includes_earlier,omitempty" doc:"The panel did not run before, so days before it, of the same month, are counted in this one."`
}

// UsageMonth is one month.
type UsageMonth struct {
	Month            string `json:"month" doc:"YYYY-MM."`
	HighestDiskBytes int64  `json:"highest_disk_bytes"`
	TrafficBytes     int64  `json:"traffic_bytes" doc:"Up to the month's last reading, also from before the first one."`
}

type websiteUsageHistoryOutput struct{ Body WebsiteUsageHistory }

const (
	usageHistoryMissing = "This panel does not keep a website's disk use and traffic by day. The website is not affected. Ask whoever runs this server to restart the Sifruno panel; if this stays, the panel's log says why."
	usageHistoryUnread  = "The disk use and traffic by day could not be read from the panel's own files. The website is not affected. Try again in a minute."
)

func registerUsageHistory(a huma.API, o Options) {
	op := huma.Operation{OperationID: "get-website-usage-history", Method: http.MethodGet, Path: "/api/v1/websites/sites/{account_id}/usage-history", SkipValidateParams: true}
	huma.Register(a, op, func(ctx context.Context, in *websiteInput) (*websiteUsageHistoryOutput, error) {
		site, account, err := findWebsite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if site.State == partlyDeleted {
			return nil, huma.Error409Conflict(websitePartly)
		}
		if o.UsageHistory == nil {
			return nil, huma.Error503ServiceUnavailable(usageHistoryMissing)
		}
		h, err := o.UsageHistory.Read(account.ID)
		if err != nil {
			return nil, huma.Error503ServiceUnavailable(usageHistoryUnread, errors.New("usage history: "+err.Error()))
		}
		return &websiteUsageHistoryOutput{Body: usageHistory(h)}, nil
	})
}

func usageHistory(h usagedays.History) WebsiteUsageHistory {
	out := WebsiteUsageHistory{Today: h.Today, Since: h.Since, Days: make([]UsageDay, 0, len(h.Days)), Months: make([]UsageMonth, 0, len(h.Months))}
	for _, d := range h.Days {
		out.Days = append(out.Days, UsageDay(d))
	}
	for _, m := range h.Months {
		out.Months = append(out.Months, UsageMonth(m))
	}
	return out
}
