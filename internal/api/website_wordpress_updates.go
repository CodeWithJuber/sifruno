package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// A website's WordPress updates, on its page: which parts of its WordPress
// (core, plugins, themes) have a newer version on wordpress.org. The hosting
// account service (the root broker) asks WP-CLI as the website's own user
// and changes nothing; updating is a separate step. The route sits under
// /api/v1/websites/, so the wizard's admission applies: a session. It is
// the admin's (customer_routes.go).

// WebsiteWordPressUpdates is what the check found.
type WebsiteWordPressUpdates struct {
	AccountID string                         `json:"account_id"`
	Version   string                         `json:"version" doc:"The WordPress version the website runs."`
	Core      []hostaccounts.WordPressUpdate `json:"core" doc:"Newer WordPress versions, name wordpress; empty when none is due."`
	Plugins   []hostaccounts.WordPressUpdate `json:"plugins" doc:"Plugins with a newer version, by folder name; empty when none is due."`
	Themes    []hostaccounts.WordPressUpdate `json:"themes" doc:"Themes with a newer version, by folder name; empty when none is due."`
	CheckedAt time.Time                      `json:"checked_at" doc:"When the panel asked, UTC."`
}

type websiteWordPressUpdatesOutput struct{ Body WebsiteWordPressUpdates }

const (
	wordPressUpdatesRoute    = "/api/v1/websites/sites/{account_id}/wordpress-updates"
	wordPressUpdatesNotSetUp = "This server cannot check websites for WordPress updates yet, so none are shown. Update Sifruno on the server, then try again."
	wordPressUpdatesNotWP    = "This website has no WordPress that the panel can read, so there are no WordPress updates to show. If WordPress is in a folder of its own, check it in WordPress itself."
	wordPressUpdatesNotLive  = "This website is suspended or not set up yet, so it cannot be checked for updates. Whoever runs this server can resume it."
	wordPressUpdatesBusy     = "Another check, an install or a change is running for this website, so it was not checked now. Wait a minute, then check again."
	wordPressUpdatesFailed   = "WordPress could not finish the update check, so no updates are shown. It often means wordpress.org did not answer, or the website's wp-config.php has an error. Try again in a few minutes; the technical details show what WordPress said."
	wordPressUpdatesNoAnswer = "The server did not answer the update check, so no updates are shown. Reload the page to try again."
	// The broker's own limit is 3 minutes; the page waits a little longer.
	wordPressUpdatesWait = 4 * time.Minute
)

// What the first sentence leaves out, for Technical details.
var wordPressUpdatesNotSetUpNote = errors.New("account service: no WordPress update check; update Sifruno, then restart the account service (sifruno-broker)")

var wordPressUpdatesPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/wordpress-updates$`)

// isWordPressUpdatesRead is the check's GET, which waits on WP-CLI and
// wordpress.org longer than a page's usual minute.
func isWordPressUpdatesRead(r *http.Request) bool {
	return r.Method == http.MethodGet && wordPressUpdatesPath.MatchString(r.URL.Path)
}

func registerWebsiteWordPressUpdates(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-website-wordpress-updates", Method: http.MethodGet, Path: wordPressUpdatesRoute, SkipValidateParams: true,
		Summary:     "Check a website's WordPress for updates",
		Description: "Asks wordpress.org, through WP-CLI running as the website's user, which of the website's WordPress core, plugins and themes have a newer version. Changes nothing. Takes up to a few minutes. 409 when the website has no WordPress, is not live, or another check or install is running.",
	}, func(ctx context.Context, in *websiteInput) (*websiteWordPressUpdatesOutput, error) {
		site, account, err := findWebsite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if site.State == partlyDeleted {
			return nil, huma.Error409Conflict(websitePartly)
		}
		if account.State == "recovery_required" {
			return nil, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
		}
		if account.State != "active" {
			return nil, huma.Error409Conflict(wordPressUpdatesNotLive, websiteSuspendedNote)
		}
		service, ok := o.Accounts.(hostaccounts.WordPressUpdatesService)
		if !ok {
			return nil, huma.Error503ServiceUnavailable(wordPressUpdatesNotSetUp, wordPressUpdatesNotSetUpNote)
		}
		found, err := service.WordPressUpdates(ctx, account.ID, hostaccounts.WordPressUpdatesInput{ExpectedRevision: account.Revision}, siteActor(ctx))
		if err != nil {
			return nil, wordPressUpdatesError(err)
		}
		return &websiteWordPressUpdatesOutput{Body: WebsiteWordPressUpdates{
			AccountID: account.ID, Version: found.Version, Core: found.Core, Plugins: found.Plugins, Themes: found.Themes, CheckedAt: time.Now().UTC().Truncate(time.Second),
		}}, nil
	})
}

func wordPressUpdatesError(err error) error {
	technical := errors.New("account service: " + err.Error())
	var failed *hostaccounts.WordPressCheckError
	switch {
	case errors.As(err, &failed):
		return huma.Error422UnprocessableEntity(wordPressUpdatesFailed, errors.New("WP-CLI: "+failed.Detail))
	case errors.Is(err, hostaccounts.ErrNotWordPress):
		return huma.Error409Conflict(wordPressUpdatesNotWP)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(websiteNotFound, technical)
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(wordPressUpdatesBusy, technical)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(websiteRecovery, technical, websiteRecoveryNote)
	default:
		return huma.Error503ServiceUnavailable(wordPressUpdatesNoAnswer, technical)
	}
}
