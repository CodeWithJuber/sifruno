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
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
	"sifruno/internal/operator"
)

// A website's PHP settings, on its Settings page: memory, upload and post
// sizes, run and input times, and input variables. The hosting account
// service (the root broker) checks, records and installs them; the panel
// checks them first, to say what is wrong with each, and joins them with the
// settings a move carried. Both routes sit under /api/v1/websites/, so the
// wizard's admission applies: a session, and for the POST also Origin, CSRF
// and the strict body check below. A customer changes its own website's
// settings as far as an admin allows (php_limits.go), and none until then.

// WebsitePHPSettings is what a website runs with, and what its page can
// change.
type WebsitePHPSettings struct {
	AccountID      string              `json:"account_id" doc:"The website's hosting account."`
	Revision       uint64              `json:"revision" doc:"The hosting account's revision. A change sends it back as expected_revision."`
	MemoryLimitMax string              `json:"memory_limit_max" doc:"The highest memory_limit this website can have: its memory, in M."`
	Editable       []string            `json:"editable" doc:"The settings this session can change, in the order the page lists them: all six for an admin; for a customer those an admin allows (php-limits) and the old server did not lock."`
	Limits         []WebsitePHPLimit   `json:"limits" doc:"For a customer, the highest value of each setting in editable. Empty for an admin, whom only each setting's own range limits."`
	LimitsRevision *uint64             `json:"limits_revision,omitempty" doc:"For a customer only: the revision of what an admin allows. A customer's change sends it back."`
	Settings       []WebsitePHPSetting `json:"settings" doc:"What the website runs with, one per name, sorted by name: every setting a move carried and every one set on this page. A name not listed has PHP's default."`
	RaisedByAI     []WebsitePHPRaised  `json:"raised_by_ai" doc:"The limits AI help raised by itself, where an admin turned that on, and that nobody changed since."`
}

// WebsitePHPSetting is one setting the website runs with.
type WebsitePHPSetting struct {
	Name   string `json:"name"`
	Value  string `json:"value" doc:"As PHP reads it. A memory_limit above the website's memory shows that memory, which is what the website gets."`
	Source string `json:"source" enum:"panel,move" doc:"panel: set on the website's page. move: carried from the old server when the website was moved here."`
	Locked bool   `json:"locked" doc:"The old server locked it (php_admin_value), so the website's own code cannot change it with ini_set or a .user.ini. A value set on the page keeps the lock."`
}

// WebsitePHPLimit is the highest value a customer may set for one setting.
type WebsitePHPLimit struct {
	Name  string `json:"name"`
	Value string `json:"value" doc:"For memory_limit never more than memory_limit_max."`
}

// WebsitePHPSettingsBody replaces the page's whole set. The middleware has
// already checked its shape.
type WebsitePHPSettingsBody struct {
	Settings         []WebsitePHPSettingInput `json:"settings" maxItems:"6" doc:"The whole set. A setting left out goes back to what the move set, or to PHP's default; an empty list clears them all. For a customer: every setting in editable; the others stay as they are, and naming one is refused (422)."`
	ExpectedRevision uint64                   `json:"expected_revision" minimum:"1" doc:"The revision the website's entry had."`
	LimitsRevision   *uint64                  `json:"limits_revision,omitempty" doc:"For a customer: the limits_revision the settings were read with. The form shows only what was open to it then, so a change made from another set of limits is refused (409). An admin sends none."`
}

// WebsitePHPSettingInput is one setting to set.
type WebsitePHPSettingInput struct {
	Name  string `json:"name" enum:"memory_limit,upload_max_filesize,post_max_size,max_execution_time,max_input_time,max_input_vars"`
	Value string `json:"value" doc:"memory_limit: 32M up to memory_limit_max. upload_max_filesize and post_max_size: 1M to 2G, and post_max_size at least upload_max_filesize when both are sent. A size is 1 to 5 digits, the first not 0, then K, M or G. max_execution_time and max_input_time: 1 to 3600 seconds; max_input_vars: 100 to 100000; plain digits, the first not 0."`
}

type websitePHPSettingsOutput struct{ Body WebsitePHPSettings }
type websitePHPSettingsInput struct {
	AccountID string `path:"account_id"`
	Body      WebsitePHPSettingsBody
}

const (
	phpSettingsNotSetUp    = "This server does not offer PHP settings for websites, so they cannot be shown or changed."
	phpSettingsNotActive   = "This website is suspended, so its PHP settings cannot change. Whoever runs this server can resume it."
	phpSettingsUnreadable  = "The server did not answer with this website's PHP settings, so they cannot be shown. Reload the page to try again."
	phpSettingsUnchecked   = "The server did not answer with this website's PHP settings, so nothing changed. Reload the page and try again."
	phpSettingsRecovery    = "The server has an unfinished change to check first, so this website's PHP settings cannot be shown. Whoever runs this server can check the hosting account."
	phpSettingsRejected    = "The web server's configuration test failed with these PHP settings, so nothing changed. As root on this server, run /usr/local/lsws/bin/openlitespeed -t: it names what the web server refuses. Put that right, then try again."
	websitePHPSettingsSet  = "PHP settings changed on the website's page"
	phpSettingsBodyLimit   = 4096
	phpSettingsRoute       = "/api/v1/websites/sites/{account_id}/php-settings"
	phpSettingsBodyShape   = "settings must be a list of at most 6 settings, each with exactly a name and a value, both text."
	phpSettingsBodyNeeds   = "The request needs settings and expected_revision."
	phpSettingsBodyUnknown = "The request has a field this form does not use. Send only settings, expected_revision and, as a customer, limits_revision."
	// What the session may change is not what the page was made from: an
	// admin saved other limits since, or began or ended viewing as a
	// customer. The page left out what it could not change, so the server
	// could not tell that from a setting the person cleared.
	phpSettingsOtherLimits = "What can be changed here is not the same as when this page loaded, so nothing was saved. Reload the page, then make your change again."
)

// What the sentences above leave out, for Technical details.
var phpSettingsNotSetUpNote = errors.New("account service: no PHP settings operation; update Sifruno, then restart the Panel helper (sifruno-broker)")

// phpSettingsWrong is the first sentence of a set refused for its values:
// each entry that is wrong has its own line in errors.
func phpSettingsWrong(n int) string {
	if n == 1 {
		return "The PHP settings were not saved: one of them is not a value this website can use. Correct it, then save again."
	}
	return fmt.Sprintf("The PHP settings were not saved: %d of them are not values this website can use. Correct them, then save again.", n)
}

var phpSettingsPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/php-settings$`)

// allowedPHPSettingsMutation is the settings' POST, whose body is checked
// by preparePHPSettingsJSON instead of the wizard's text-only rule.
func allowedPHPSettingsMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && phpSettingsPath.MatchString(r.URL.Path)
}

// preparePHPSettingsJSON bounds and checks the settings' body before Huma
// decodes it: JSON, at most 4 KiB, one object with settings,
// expected_revision and at most limits_revision, the revisions whole
// numbers, and settings an array of at most 6 objects with exactly name and
// value, both text. Keys are compared exactly, since Go's decoder would take
// another case. Nothing from the body is echoed; the handler says what is
// wrong with each value.
func preparePHPSettingsJSON(w http.ResponseWriter, r *http.Request) bool {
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
	raw, err := io.ReadAll(io.LimitReader(r.Body, phpSettingsBodyLimit+1))
	if err != nil {
		return fail(400, "The request could not be read.")
	}
	if len(raw) > phpSettingsBodyLimit {
		return fail(413, "The request is larger than 4 KB.")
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
		if key != "settings" && key != "expected_revision" && key != "limits_revision" {
			return fail(422, phpSettingsBodyUnknown)
		}
		if seen[key] {
			return fail(422, "The request has the field "+key+" more than once.")
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return fail(400, "The request must be one JSON object.")
		}
		if key != "settings" {
			v := bytes.TrimSpace(value)
			if _, err := strconv.ParseInt(string(v), 10, 64); err != nil || !wholeNumber.Match(v) {
				return fail(422, key+" must be a whole number.")
			}
			continue
		}
		if !phpSettingsShape(value) {
			return fail(422, phpSettingsBodyShape)
		}
	}
	if !seen["settings"] || !seen["expected_revision"] {
		return fail(422, phpSettingsBodyNeeds)
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	return true
}

// phpSettingsShape checks the settings array's shape.
func phpSettingsShape(raw json.RawMessage) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('[') {
		return false
	}
	for n := 0; d.More(); n++ {
		if n >= len(hostaccounts.PHPSettingNames) {
			return false
		}
		if t, err := d.Token(); err != nil || t != json.Delim('{') {
			return false
		}
		seen := map[string]bool{}
		for d.More() {
			t, _ := d.Token()
			key, _ := t.(string)
			if (key != "name" && key != "value") || seen[key] {
				return false
			}
			seen[key] = true
			if v, err := d.Token(); err != nil {
				return false
			} else if _, ok := v.(string); !ok {
				return false
			}
		}
		if t, err := d.Token(); err != nil || t != json.Delim('}') || len(seen) != 2 {
			return false
		}
	}
	return true
}

// websitePHPSettings is the answer for a view the account service gave.
func websitePHPSettings(v hostaccounts.PHPSettingsView) WebsitePHPSettings {
	out := WebsitePHPSettings{AccountID: v.AccountID, Revision: v.Revision, MemoryLimitMax: hostaccounts.MemoryLimitMax(v.MemoryMiB), Editable: append([]string{}, hostaccounts.PHPSettingNames...), Limits: []WebsitePHPLimit{}, Settings: []WebsitePHPSetting{}, RaisedByAI: []WebsitePHPRaised{}}
	for _, s := range v.InEffect() {
		out.Settings = append(out.Settings, WebsitePHPSetting{Name: s.Name, Value: s.Value, Source: s.Source, Locked: s.Locked})
	}
	return out
}

// phpSettingsReadError explains a read that failed.
func phpSettingsReadError(err error, unanswered string) error {
	technical := errors.New("account service: " + err.Error())
	switch {
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(websiteNotFound, technical)
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(phpSettingsRecovery, technical, websiteRecoveryNote)
	default:
		return huma.Error503ServiceUnavailable(unanswered, technical)
	}
}

// phpSettingsToChange is a website's settings for a change of them: only while
// the website is active and still at the revision the change was made from.
// The page's route and AI help (ai_help_auto.go) both ask here, and both make
// the change with setPHPSettings: there is no other way to one.
func phpSettingsToChange(ctx context.Context, service hostaccounts.PHPSettingsService, account hostaccounts.Account, expected uint64) (hostaccounts.PHPSettingsView, error) {
	none := hostaccounts.PHPSettingsView{}
	switch {
	case expected == 0:
		return none, huma.Error422UnprocessableEntity(websiteNoRevision)
	case expected != account.Revision:
		return none, huma.Error409Conflict(websiteStale)
	case account.State == "recovery_required":
		return none, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
	case account.State != "active":
		return none, huma.Error409Conflict(phpSettingsNotActive, websiteSuspendedNote)
	}
	// The range of memory_limit is the account's memory, and the answer
	// joins the set with the move's settings: both from the account
	// service, at the revision the page had.
	view, err := service.PHPSettings(ctx, account.ID)
	if err != nil {
		return none, phpSettingsReadError(err, phpSettingsUnchecked)
	}
	if view.Revision != account.Revision {
		return none, huma.Error409Conflict(websiteStale)
	}
	return view, nil
}

// setPHPSettings asks the account service for a set that was checked against
// phpSettingsToChange's view of it, at that revision. The account service
// checks it again, and refuses it while anything else on the account is
// pending.
func setPHPSettings(ctx context.Context, service hostaccounts.PHPSettingsService, account hostaccounts.Account, settings []hostaccounts.PHPSettingInput, reason, actor string) (hostaccounts.Account, error) {
	ctx, cancel := context.WithTimeout(ctx, websiteChangeLimit)
	defer cancel()
	return service.SetPHPSettings(ctx, account.ID, hostaccounts.PHPSettingsInput{Settings: settings, ExpectedRevision: account.Revision, Reason: reason}, actor)
}

// registerWebsitePHPSettings adds the Settings page's PHP settings, under
// /api/v1/websites/ with the same admission as the page's other changes.
func registerWebsitePHPSettings(a huma.API, o Options) {
	target := func(ctx context.Context, id string) (hostaccounts.PHPSettingsService, hostaccounts.Account, error) {
		site, account, err := findWebsite(ctx, o, id)
		if err != nil {
			return nil, hostaccounts.Account{}, err
		}
		if site.State == partlyDeleted {
			return nil, hostaccounts.Account{}, huma.Error409Conflict(websitePartly)
		}
		service, ok := o.Accounts.(hostaccounts.PHPSettingsService)
		if !ok {
			return nil, hostaccounts.Account{}, huma.Error503ServiceUnavailable(phpSettingsNotSetUp, phpSettingsNotSetUpNote)
		}
		return service, account, nil
	}
	// answer is a view as this session gets it.
	answer := func(ctx context.Context, view hostaccounts.PHPSettingsView) WebsitePHPSettings {
		out := websitePHPSettings(view)
		out.RaisedByAI = o.AIHelpAuto.raised(ctx, view)
		if !mayNameOthers(ctx) {
			out = out.forCustomer(customerPHP(o.PHPLimits))
		}
		return out
	}
	huma.Register(a, huma.Operation{OperationID: "get-website-php-settings", Method: http.MethodGet, Path: phpSettingsRoute, SkipValidateParams: true}, func(ctx context.Context, in *websiteInput) (*websitePHPSettingsOutput, error) {
		service, account, err := target(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		view, err := service.PHPSettings(ctx, account.ID)
		if err != nil {
			return nil, phpSettingsReadError(err, phpSettingsUnreadable)
		}
		return &websitePHPSettingsOutput{Body: answer(ctx, view)}, nil
	})
	huma.Register(a, huma.Operation{OperationID: "set-website-php-settings", Method: http.MethodPost, Path: phpSettingsRoute, MaxBodyBytes: phpSettingsBodyLimit, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}, func(ctx context.Context, in *websitePHPSettingsInput) (*websitePHPSettingsOutput, error) {
		service, account, err := target(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		if in.Body.Settings == nil {
			return nil, huma.Error422UnprocessableEntity(phpSettingsBodyNeeds)
		}
		view, err := phpSettingsToChange(ctx, service, account, in.Body.ExpectedRevision)
		if err != nil {
			return nil, err
		}
		settings := make([]hostaccounts.PHPSettingInput, len(in.Body.Settings))
		for i, s := range in.Body.Settings {
			settings[i] = hostaccounts.PHPSettingInput{Name: s.Name, Value: s.Value}
		}
		// The values first: a limit is compared only with one that is right.
		rejected, problems := phpSettingsRejected, hostaccounts.CheckPHPSettingsInput(settings, view.MemoryMiB)
		switch mine := answer(ctx, view); {
		case mayNameOthers(ctx):
			if in.Body.LimitsRevision != nil {
				return nil, huma.Error409Conflict(phpSettingsOtherLimits)
			}
		case len(mine.Editable) == 0:
			return nil, huma.Error403Forbidden(phpSettingsHostOnly)
		case in.Body.LimitsRevision == nil || *in.Body.LimitsRevision != *mine.LimitsRevision:
			return nil, huma.Error409Conflict(phpSettingsOtherLimits)
		default:
			rejected = phpSettingsCustomerNo
			if len(problems) == 0 {
				settings, problems = customerPHPSet(settings, mine, movedPHP(view))
			}
			if len(problems) == 0 {
				problems = keptPHPProblems(settings, len(in.Body.Settings), view.MemoryMiB)
			}
		}
		if len(problems) > 0 {
			details := make([]error, len(problems))
			for i, p := range problems {
				location := fmt.Sprintf("body.settings[%d].%s", p.Index, p.Field)
				if p.Index < 0 { // a setting that was left out, by its name
					location = "body." + p.Field
				}
				details[i] = &huma.ErrorDetail{Location: location, Message: p.Message, Value: p.Value}
			}
			return nil, huma.Error422UnprocessableEntity(phpSettingsWrong(len(problems)), details...)
		}
		changed, err := setPHPSettings(ctx, service, account, settings, websitePHPSettingsSet, siteActor(ctx))
		if err != nil {
			return nil, websiteChangeError(err, rejected)
		}
		o.AIHelpAuto.changedByHand(account.ID, settings)
		// The answer is the settings as the account service now has them;
		// if it does not answer the read, they are the ones just sent, in
		// the form it records them (sizes upper case).
		after, err := service.PHPSettings(ctx, account.ID)
		if err != nil || after.Revision != changed.Revision {
			after = view
			after.Revision = changed.Revision
			after.Panel = nil
			for _, s := range settings {
				after.Panel = append(after.Panel, olsweb.PHPSetting{Name: s.Name, Value: strings.ToUpper(s.Value)})
			}
		}
		return &websitePHPSettingsOutput{Body: answer(ctx, after)}, nil
	})
}
