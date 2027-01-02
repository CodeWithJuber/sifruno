package api

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/operator"
	"sifruno/internal/serverinfo"
	"sifruno/internal/servers"
	"sifruno/internal/updates"
	"sifruno/internal/version"
)

// GET /api/v1/look is what another Sifruno's Servers page reads of this one,
// with a Look only token (internal/operator/tokens.go). It is a route of its
// own because the readings the panel's pages use hold usernames, paths and
// more: this answers only servers.Look. An admin's session may read it too. A
// token with more access may not, so that nobody is led to keep one on
// another server.

const lookPath = "/api/v1/look"

// The other panel waits 5 seconds for the whole answer.
const (
	lookWait       = 3500 * time.Millisecond
	lookUpdateWait = time.Second
	lookUpdateKept = 24 * time.Hour
)

// The thresholds are Home's (web/src/shell/home-model.ts and lib): a
// certificate that should have been renewed, a disk quota filling up, a
// backup too old.
const (
	lookCertificateDays = 14
	lookDiskPercent     = 80
	lookBackupAge       = 48 * time.Hour
)

const lookTooMuchAccess = "This API token has more access than looking needs, and reading this server with it is refused so that it is not kept on another server. On this server, create a token with Look only access under Security, API tokens, and revoke this one."

type lookOutput struct{ Body servers.Look }

func registerLook(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-look", Method: http.MethodGet, Path: lookPath,
		Summary:     "What another Sifruno's Servers page shows of this server",
		Description: "An admin's session, or a Look only API token; any other token answers 403 token_not_look. The server's host name, Sifruno version, whether an update waits, disk and memory, which parts of hosting run, and each website's domain, state and why it needs a look. No secret, customer, path or log line."},
		func(ctx context.Context, _ *struct{}) (*lookOutput, error) {
			return &lookOutput{Body: lookOf(ctx, o)}, nil
		})
}

// lookAdmitted refuses a token that may do more than look.
func lookAdmitted(w http.ResponseWriter, r *http.Request) bool {
	p, ok := requestPrincipal(r.Context())
	if ok && p.TokenID != "" && !p.LookToken {
		operator.WriteError(w, 403, "token_not_look", lookTooMuchAccess)
		return false
	}
	return true
}

// lookOf reads this server. A part that cannot be read in time is left out.
func lookOf(ctx context.Context, o Options) servers.Look {
	ctx, cancel := context.WithTimeout(ctx, lookWait)
	defer cancel()
	// Beside the rest, so that a slow answer costs only itself.
	offers := make(chan *servers.LookOffers, 1)
	go func() { offers <- lookOffers(ctx, o) }()
	name, _ := os.Hostname()
	out := servers.Look{Name: name, Version: version.Current().Version, Websites: []servers.LookSite{}, Update: lookUpdate(ctx, o)}
	collector := o.Server
	if collector == nil {
		collector = serverinfo.Default()
	}
	report := collector.Snapshot(5)
	if s := report.Storage; s.UsedBytes != nil && s.TotalBytes != nil {
		out.Disk = &servers.LookSpace{UsedBytes: *s.UsedBytes, TotalBytes: *s.TotalBytes}
	}
	if m := report.Memory; m.UsedBytes != nil && m.TotalBytes != nil {
		out.Memory = &servers.LookSpace{UsedBytes: *m.UsedBytes, TotalBytes: *m.TotalBytes}
	}
	sites, err := listWebsites(ctx, o)
	select {
	case out.Offers = <-offers:
	case <-ctx.Done():
		out.Offers = offersUnknown()
	}
	if err != nil {
		return out
	}
	backups := false
	if o.Backups != nil && len(sites) > 0 {
		status, err := o.Backups.Status(ctx)
		backups = err == nil && status.Configured
	}
	now := time.Now()
	out.WebsitesKnown, out.WebsiteCount = true, len(sites)
	for _, s := range sites[:min(len(sites), servers.MaxSites)] {
		out.Websites = append(out.Websites, servers.LookSite{ID: s.AccountID, Domain: s.Domain, State: s.State, Attention: lookAttention(s, backups, now)})
	}
	return out
}

func offersUnknown() *servers.LookOffers {
	return &servers.LookOffers{Websites: servers.OfferUnknown, Email: servers.OfferUnknown, DNS: servers.OfferUnknown}
}

// lookOffers reads which parts of hosting this server offers from its
// services, as Server health lists them. Nobody types it in.
func lookOffers(ctx context.Context, o Options) *servers.LookOffers {
	out := offersUnknown()
	service := hostingServices(ctx, o)
	if service == nil {
		return out
	}
	now, err := service.HostServices(ctx)
	if err != nil {
		return out
	}
	state := func(id string) string {
		for _, item := range now.Items {
			switch {
			case item.ID != id:
			case item.State == "running" || item.State == "starting":
				return servers.OfferOn
			default:
				return servers.OfferStopped
			}
		}
		return servers.OfferOff
	}
	out.Websites, out.Email, out.DNS = state("web"), state("email"), state("dns")
	return out
}

// lookUpdate asks the release feed, which may ask GitHub. It goes on by
// itself after the wait, so that the Updates page never finds a request that
// this one cut off.
//
// For an AI assistant it asks nobody: a model decides when to ask, and how
// often. What the panel learned within a day is its answer.
func lookUpdate(ctx context.Context, o Options) string {
	if o.Releases == nil {
		return servers.UpdateUnknown
	}
	if mcpAsked(ctx) {
		if latest, ok := o.Releases.Kept(); ok && time.Since(latest.CheckedAt) < lookUpdateKept {
			return lookUpdateWord(latest)
		}
		return servers.UpdateUnknown
	}
	answer := make(chan updates.Latest, 1)
	detached := context.WithoutCancel(ctx)
	go func() { answer <- o.Releases.Latest(detached, false) }()
	select {
	case latest := <-answer:
		return lookUpdateWord(latest)
	case <-time.After(lookUpdateWait):
	}
	return servers.UpdateUnknown
}

func lookUpdateWord(latest updates.Latest) string {
	switch {
	case latest.State == updates.Found && latest.Installable && newer(latest.Tag, version.Current()):
		return servers.UpdateAvailable
	case latest.State == updates.Found || latest.State == updates.None:
		return servers.UpdateNone
	}
	return servers.UpdateUnknown
}

// lookAttention is why a website needs a look, by what Home's "Needs
// attention" says of it.
func lookAttention(s Website, backups bool, now time.Time) []string {
	out := []string{}
	if s.State == partlyDeleted {
		return append(out, servers.Repair)
	}
	if s.State == "recovery_required" {
		out = append(out, servers.Repair)
	}
	if s.SiteFolderChanged {
		out = append(out, servers.FolderChanged)
	}
	if s.State == "active" {
		until, err := time.Parse(time.RFC3339, s.HTTPS.NotAfter)
		switch {
		case !s.HTTPS.On:
			out = append(out, servers.NoCertificate)
		case err != nil:
		case !until.After(now):
			out = append(out, servers.CertificateExpired)
		case until.Sub(now) <= lookCertificateDays*24*time.Hour:
			out = append(out, servers.CertificateNotRenewed)
		}
	}
	if u := s.Usage; u != nil && u.DiskLimitBytes > 0 && float64(u.DiskUsedBytes)*100 >= float64(u.DiskLimitBytes)*lookDiskPercent {
		out = append(out, servers.Disk)
	}
	if backups && (s.State == "active" || s.State == "suspended") {
		last := s.LastBackup
		switch {
		case last == nil:
			if s.WaitsFirstNightly != nil && !*s.WaitsFirstNightly {
				out = append(out, servers.Backup)
			}
		case last.Status != "succeeded" || now.Sub(last.FinishedAt) > lookBackupAge:
			out = append(out, servers.Backup)
		}
	}
	return out
}
