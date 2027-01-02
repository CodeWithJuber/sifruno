package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/sitebackups"
)

// A website's WordPress updates, on its page: which parts of its WordPress
// (core, plugins, themes) have a newer version on wordpress.org. The hosting
// account service (the root broker) asks WP-CLI as the website's own user
// and changes nothing; updating is a separate step. Both routes are the
// website's customers' too, as far as its plan lets them
// (customer_routes.go, plan_tools.go). A check can keep WordPress and the
// server busy for minutes, so a customer has one at a time over all its
// websites, a few seconds between two, and the server runs a few of them at
// once (the limits of "Check now", dns_check.go). An admin's are not counted.
// A check holds the website, so that it can be neither suspended nor changed:
// after a customer's the website rests for four times as long as it took
// (wordPressChecks), and while a job has the website's backup slot none starts.
//
// Updating is the second route: a job in the website's backup slot
// (sitebackups.UpdateWordPress) that backs the website up, has the broker
// update the parts named, and asks for the home page again. The page reads
// its progress and result from the website's backups (last_update), with the
// backup to restore when the home page stopped answering. Each update keeps a
// full backup of the website for a week, so its customers, the people on their
// logins and its reseller together may start wordPressUpdatesADay of them in 24
// hours. One that did not get as far as its backup does not count.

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
	wordPressUpdatesNotSetUp = "This server cannot check websites for WordPress updates yet, so none are shown. Whoever runs this server can update Sifruno to get this."
	wordPressUpdatesNotWP    = "This website has no WordPress that the panel can read, so there are no WordPress updates to show. If WordPress is in a folder of its own, check it in WordPress itself."
	wordPressUpdatesNotLive  = "This website is suspended or not set up yet, so it cannot be checked for updates. Whoever runs this server can resume it."
	wordPressUpdatesBusy     = "Another check, an install or a change is running for this website, so it was not checked now. Wait a minute, then check again."
	wordPressUpdatesFailed   = "WordPress could not finish the update check, so no updates are shown. It often means wordpress.org did not answer, or the website's wp-config.php has an error. Try again in a few minutes; the technical details show what WordPress said."
	wordPressUpdatesNoAnswer = "The server did not answer the update check, so no updates are shown. Reload the page to try again."
	// What a customer's check asked for too soon says.
	wordPressUpdatesStillOn = "A check for WordPress updates is still running on one of your websites. Wait for it to finish, then check again."
	wordPressUpdatesTooSoon = "You checked for WordPress updates a moment ago. Wait a few seconds, then check again."
	wordPressUpdatesInTurn  = "The server is checking other websites for updates just now. Wait a minute, then check again."
	// What a website's customer reads after a check that took long, with the
	// whole minutes left.
	wordPressUpdatesRest = "The last check for WordPress updates on this website took long, so it was not checked now: the next one waits, to leave the website free for other work. Check again in %s."
	// The broker's own limit is 3 minutes; the page waits a little longer.
	wordPressUpdatesWait = 4 * time.Minute
)

// wordPressUpdatesADay is how many updates a website's customers may start in
// 24 hours: one, one more for what was left, and one after a repair. Tests set it.
var wordPressUpdatesADay = 3

// wordPressRestFactor: after a customer's check a website rests for this many
// times as long as it took, so checks one after the other hold it for at most a
// fifth of the time.
const wordPressRestFactor = 4

// wordPressChecks is what the panel keeps of each website's last check, until
// it restarts: when its customers may check again, and what it listed, the
// only parts they may then ask to update.
type wordPressChecks struct {
	mu     sync.Mutex
	rests  map[string]time.Time
	listed map[string]sitebackups.WordPressParts
}

// rest is how long the website's next customer check waits.
func (c *wordPressChecks) rest(id string, now time.Time) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if left := c.rests[id].Sub(now); left > 0 {
		return left
	}
	delete(c.rests, id)
	return 0
}

// ended has the website rest after a customer's check.
func (c *wordPressChecks) ended(id string, began, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if until := now.Add(wordPressRestFactor * now.Sub(began)); until.After(c.rests[id]) {
		c.rests[id] = until
	}
}

func (c *wordPressChecks) found(id string, u hostaccounts.WordPressUpdates) {
	names := func(list []hostaccounts.WordPressUpdate) (out []string) {
		for _, item := range list {
			out = append(out, item.Name)
		}
		return out
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listed[id] = sitebackups.WordPressParts{Core: len(u.Core) > 0, Plugins: names(u.Plugins), Themes: names(u.Themes)}
}

// offered says whether the website's last check listed all of parts, or
// whether there is none to compare with.
func (c *wordPressChecks) offered(id string, parts sitebackups.WordPressParts) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	last, ok := c.listed[id]
	within := func(names, listed []string) bool {
		return !slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(listed, name) })
	}
	return !ok || (last.Core || !parts.Core) && within(parts.Plugins, last.Plugins) && within(parts.Themes, last.Themes)
}

// waitWords is a wait for a sentence, rounded up: "1 minute", "12 minutes",
// "1 hour", "5 hours".
func waitWords(wait time.Duration) string {
	n, unit := int((wait+time.Minute-1)/time.Minute), "minute"
	if n >= 60 {
		n, unit = int((wait+time.Hour-1)/time.Hour), "hour"
	}
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// WebsiteWordPressUpdateBody names what to update, as the check listed it.
type WebsiteWordPressUpdateBody struct {
	ExpectedRevision uint64   `json:"expected_revision" doc:"The revision the website had when the page loaded."`
	Core             bool     `json:"core,omitempty" doc:"Update WordPress itself to the newest version."`
	Plugins          []string `json:"plugins,omitempty" doc:"Plugins to update, by folder name as the check lists them."`
	Themes           []string `json:"themes,omitempty" doc:"Themes to update, by folder name as the check lists them."`
}

type websiteWordPressUpdateInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteWordPressUpdateBody
}

const (
	// The broker takes at most 100 names in one update.
	wordPressUpdateMaxNames  = 100
	wordPressUpdateNothing   = "Choose at least one part of WordPress to update. Nothing was started."
	wordPressUpdateBadName   = "A plugin or theme name is not one the update check lists, so nothing was started. Check for updates again, then update from that list."
	wordPressUpdateTooMany   = "One update can name at most 100 plugins and themes together, so nothing was started. Update them in smaller groups."
	wordPressUpdateNotWP     = "This website is not a WordPress website, so there is nothing to update. Nothing was started."
	wordPressUpdateNotSetUp  = "This server cannot update WordPress from the panel yet, so nothing was started. Whoever runs this server can update Sifruno to get this."
	wordPressUpdateNoBackup  = "An update makes a backup first, and backups are not set up on this server, so nothing was updated. Whoever runs this server can set them up."
	wordPressUpdateNotListed = "The last check did not list everything this asks to update, so nothing was started. Check for updates again, then update from that list."
	// With how many updates, and when the next may start.
	wordPressUpdateTooOften = "Each update keeps a full backup of the website, so it can be updated from here %d times in 24 hours, and it has been. Nothing was started. Try again in %s, or update it in WordPress admin under Dashboard, then Updates."
	wordPressUpdateBusySlot = "This website already has a backup, restore or update running. Wait for it to finish, then try again."
)

// What the first sentence leaves out, for Technical details.
var wordPressUpdatesNotSetUpNote = errors.New("account service: no WordPress update check; update Sifruno, then restart the Panel helper (sifruno-broker)")

var wordPressUpdatesPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/wordpress-updates$`)

// isWordPressUpdatesRead is the check's GET, which waits on WP-CLI and
// wordpress.org longer than a page's usual minute.
func isWordPressUpdatesRead(r *http.Request) bool {
	return r.Method == http.MethodGet && wordPressUpdatesPath.MatchString(r.URL.Path)
}

func registerWebsiteWordPressUpdates(a huma.API, o Options) {
	limits := newDNSCheckLimiter()
	checks := &wordPressChecks{rests: map[string]time.Time{}, listed: map[string]sitebackups.WordPressParts{}}
	huma.Register(a, huma.Operation{OperationID: "get-website-wordpress-updates", Method: http.MethodGet, Path: wordPressUpdatesRoute, SkipValidateParams: true,
		Summary:     "Check a website's WordPress for updates",
		Description: "Asks wordpress.org, through WP-CLI running as the website's user, which of the website's WordPress core, plugins and themes have a newer version. Changes nothing. Takes up to a few minutes. 409 when the website has no WordPress, is not live, or another check, an install or a backup job is running. A customer has one check at a time, a few seconds between two, and waits its turn while the server runs several, and a website waits after a customer's check four times as long as that took: 429 with Retry-After.",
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
		// A job in its backup does not hold the website yet, and would find it
		// held by this check when it came to the update.
		if o.Backups != nil && o.Backups.Site(account.ID).Running != nil {
			return nil, huma.Error409Conflict(wordPressUpdatesBusy)
		}
		if p, _ := requestPrincipal(ctx); !mayNameOthers(ctx) {
			if left := checks.rest(account.ID, dnsCheckNow()); left > 0 {
				return nil, huma.ErrorWithHeaders(huma.Error429TooManyRequests(fmt.Sprintf(wordPressUpdatesRest, waitWords(left))), http.Header{"Retry-After": {retryAfter(left)}})
			}
			wait, why, ok := limits.start(p.Customer, dnsCheckNow())
			if !ok {
				switch why {
				case dnsCheckStillOn:
					why = wordPressUpdatesStillOn
				case dnsCheckServerBusy:
					why = wordPressUpdatesInTurn
				default:
					why = wordPressUpdatesTooSoon
				}
				return nil, huma.ErrorWithHeaders(huma.Error429TooManyRequests(why), http.Header{"Retry-After": {retryAfter(wait)}})
			}
			began := dnsCheckNow()
			defer func() {
				now := dnsCheckNow()
				checks.ended(account.ID, began, now)
				limits.done(p.Customer, now)
			}()
			// The broker ends a check it began also when nobody waits for it
			// any more, so the limit waits for it too.
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), wordPressUpdatesWait)
			defer cancel()
		}
		found, err := service.WordPressUpdates(ctx, account.ID, hostaccounts.WordPressUpdatesInput{ExpectedRevision: account.Revision}, siteActor(ctx))
		if err != nil {
			return nil, wordPressUpdatesError(err)
		}
		checks.found(account.ID, found)
		return &websiteWordPressUpdatesOutput{Body: WebsiteWordPressUpdates{
			AccountID: account.ID, Version: found.Version, Core: found.Core, Plugins: found.Plugins, Themes: found.Themes, CheckedAt: time.Now().UTC().Truncate(time.Second),
		}}, nil
	})
	huma.Register(a, huma.Operation{OperationID: "update-website-wordpress", Method: http.MethodPost, Path: wordPressUpdatesRoute, DefaultStatus: http.StatusAccepted, MaxBodyBytes: 16 << 10, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Update a website's WordPress, with a backup first",
		Description: "Starts a job: a backup of the website, then WP-CLI updates the parts named as the website's user, then the panel asks for the home page again. Nothing is updated unless the backup succeeded. Read the progress and result from the website's backups (running, last_update). 409 when the website is busy, not live or not WordPress, or backup storage is not set up. A customer may name only what the website's last check listed (422), and a website's customers may start 3 updates in 24 hours that got as far as their backup: 429 with Retry-After.",
	}, func(ctx context.Context, in *websiteWordPressUpdateInput) (*websiteBackupStartedOutput, error) {
		site, account, err := backupReadySiteOr(ctx, o, in.AccountID, wordPressUpdateNoBackup)
		if err != nil {
			return nil, err
		}
		b := in.Body
		switch {
		case account.State != "active":
			return nil, huma.Error409Conflict(wordPressUpdatesNotLive, websiteSuspendedNote)
		case site.Kind != "wordpress":
			return nil, huma.Error409Conflict(wordPressUpdateNotWP)
		case b.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case b.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		case !b.Core && len(b.Plugins) == 0 && len(b.Themes) == 0:
			return nil, huma.Error422UnprocessableEntity(wordPressUpdateNothing)
		case len(b.Plugins)+len(b.Themes) > wordPressUpdateMaxNames:
			return nil, huma.Error422UnprocessableEntity(wordPressUpdateTooMany)
		case !wordPressNames(b.Plugins) || !wordPressNames(b.Themes):
			return nil, huma.Error422UnprocessableEntity(wordPressUpdateBadName)
		}
		parts := sitebackups.WordPressParts{Core: b.Core, Plugins: b.Plugins, Themes: b.Themes}
		// As for a malware scan, an admin does not wait, viewing as a customer too.
		aDay := 0
		if scanRequest(ctx).Limited {
			aDay = wordPressUpdatesADay
			if !checks.offered(account.ID, parts) {
				return nil, huma.Error422UnprocessableEntity(wordPressUpdateNotListed)
			}
		}
		started, err := o.Backups.UpdateWordPress(ctx, account, parts, siteActor(ctx), aDay)
		var often *sitebackups.TooManyUpdatesError
		switch {
		case errors.As(err, &often):
			return nil, huma.ErrorWithHeaders(huma.Error429TooManyRequests(fmt.Sprintf(wordPressUpdateTooOften, aDay, waitWords(often.Left))), http.Header{"Retry-After": {retryAfter(often.Left)}})
		case errors.Is(err, sitebackups.ErrBusy):
			return nil, huma.Error409Conflict(wordPressUpdateBusySlot)
		case errors.Is(err, sitebackups.ErrNoWordPressUpdate):
			return nil, huma.Error503ServiceUnavailable(wordPressUpdateNotSetUp, wordPressUpdatesNotSetUpNote)
		case err != nil:
			return nil, huma.Error503ServiceUnavailable(wordPressUpdatesNoAnswer, errors.New(err.Error()))
		}
		return &websiteBackupStartedOutput{Body: websiteBackupStartedBody{Running: started}}, nil
	})
}

// allowedWordPressUpdateMutation is the update's POST.
func allowedWordPressUpdateMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && wordPressUpdatesPath.MatchString(r.URL.Path)
}

// wordPressUpdateBodyLimit holds 100 names of 100 characters with room.
const wordPressUpdateBodyLimit = 16 << 10

// prepareWordPressUpdateJSON bounds and checks the update's body before Huma
// decodes it: JSON, at most 16 KiB, one object with expected_revision (a
// whole number) and at most core (true or false) and plugins and themes
// (arrays of text), each once. Keys are compared exactly, since Go's
// decoder would take another case. The handler checks the names.
func prepareWordPressUpdateJSON(w http.ResponseWriter, r *http.Request) bool {
	fail := func(status int, message string) bool {
		operator.WriteError(w, status, "invalid_request", message)
		return false
	}
	ct, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		return fail(415, "Send the request as JSON.")
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(io.LimitReader(r.Body, wordPressUpdateBodyLimit+1))
	if err != nil {
		return fail(400, "The request could not be read.")
	}
	if len(raw) > wordPressUpdateBodyLimit {
		return fail(413, "The request is larger than 16 KB.")
	}
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return fail(400, "The request must be one JSON object.")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return fail(400, "The request must be one JSON object.")
	}
	seen := map[string]bool{}
	for d.More() {
		t, _ := d.Token()
		key, _ := t.(string)
		if seen[key] {
			return fail(422, "The request has the field "+key+" more than once.")
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return fail(400, "The request must be one JSON object.")
		}
		value = bytes.TrimSpace(value)
		switch key {
		case "expected_revision":
			if !wholeNumber.Match(value) {
				return fail(422, "expected_revision must be a whole number.")
			}
		case "core":
			if string(value) != "true" && string(value) != "false" {
				return fail(422, "core must be true or false.")
			}
		case "plugins", "themes":
			var names []string
			if value[0] != '[' || json.Unmarshal(value, &names) != nil {
				return fail(422, key+" must be a list of names.")
			}
		default:
			return fail(422, "The request may hold only expected_revision, core, plugins and themes.")
		}
	}
	if !seen["expected_revision"] {
		return fail(422, websiteNoRevision)
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	return true
}

// wordPressSlug is a plugin or theme folder name as the broker takes it.
var wordPressSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)

// wordPressNames checks a list of names: each a folder name, each once.
func wordPressNames(names []string) bool {
	seen := map[string]bool{}
	for _, name := range names {
		if !wordPressSlug.MatchString(name) || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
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
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(websiteRecovery, technical, websiteRecoveryNote)
	default:
		return huma.Error503ServiceUnavailable(wordPressUpdatesNoAnswer, technical)
	}
}
