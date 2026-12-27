package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/aiauto"
	"sifruno/internal/aihelp"
	"sifruno/internal/alerts"
	"sifruno/internal/hostaccounts"
)

// "Let AI help raise PHP limits by itself", for one website: whether it is on,
// and turning it on or off. What it then does is ai_help_auto.go's. Turning it
// on lets log lines leave with nobody reading them first, so the routes are an
// admin's own session only, like the rest of AI help: the customer table
// refuses a restricted session and an admin viewing as a customer (adminOnly),
// no token area holds them, and aiHelpAdmin asks again.

const aiAutoRoute = "/api/v1/ai-help/websites/{account_id}/automatic"

// aiAutoFields are the save's keys for prepareStrictJSON: on, a ceiling for
// each limit, and the AI help settings the admin was shown.
func aiAutoFields() []wizardField {
	out := []wizardField{{name: "on", flag: true}, {name: "ai_help_revision", whole: true}}
	for _, name := range aiauto.Limits {
		out = append(out, wizardField{name: name})
	}
	return out
}

// AIHelpAutomatic is what a website's page shows an admin.
type AIHelpAutomatic struct {
	AIHelpOn       bool                   `json:"ai_help_on" doc:"Whether AI help itself is on. While it is off this cannot be turned on."`
	Service        string                 `json:"service" doc:"The host the log lines would go to, as the AI help settings are now."`
	Local          bool                   `json:"local" doc:"Whether that is this server itself."`
	AIHelpRevision uint64                 `json:"ai_help_revision" doc:"The AI help settings' revision. Turning this on names it, so that an admin agrees to the service shown."`
	On             bool                   `json:"on"`
	Since          string                 `json:"since,omitempty" doc:"When it was turned on, RFC 3339."`
	By             string                 `json:"by,omitempty" doc:"The admin who turned it on; empty for a session opened with the access key."`
	Stopped        *AIHelpAutomaticEvent  `json:"stopped,omitempty" doc:"Why it stopped by itself. It stays off until an admin turns it on again."`
	Last           *AIHelpAutomaticEvent  `json:"last,omitempty" doc:"What came of the last new lines that said PHP hit a limit."`
	Limits         []AIHelpAutomaticLimit `json:"limits" doc:"The limits it may raise."`
	EveryMinutes   int                    `json:"every_minutes" doc:"How often the log is looked at. Looking sends nothing."`
	AsksADay       int                    `json:"asks_a_day" doc:"The most requests to the service in 24 hours for this website."`
	AskedToday     int                    `json:"asked_today" doc:"How many there were in the last 24 hours."`
}

// AIHelpWebsite is a website AI help may change by itself.
type AIHelpWebsite struct {
	AccountID string `json:"account_id"`
	Domain    string `json:"domain"`
}

// websites are the ones it is on for, by domain.
func (a *AIHelpAuto) websites() []AIHelpWebsite {
	out := []AIHelpWebsite{}
	if a == nil {
		return out
	}
	for id, site := range a.store.All() {
		if site.On {
			out = append(out, AIHelpWebsite{AccountID: id, Domain: site.Domain})
		}
	}
	slices.SortFunc(out, func(x, y AIHelpWebsite) int {
		return cmp.Or(strings.Compare(x.Domain, y.Domain), strings.Compare(x.AccountID, y.AccountID))
	})
	return out
}

// AIHelpAutomaticEvent is what happened, and when.
type AIHelpAutomaticEvent struct {
	Said string `json:"said"`
	At   string `json:"at"`
}

// AIHelpAutomaticLimit is one limit and how far it may be raised.
type AIHelpAutomaticLimit struct {
	Name    string `json:"name" enum:"memory_limit,post_max_size,max_execution_time,max_input_time,max_input_vars"`
	Now     string `json:"now" doc:"What the website has; empty when that is not known, or is no limit. It is then left alone."`
	Ceiling string `json:"ceiling" doc:"The highest value an admin allowed while it is on; empty for a limit that is left alone."`
	Most    string `json:"most" doc:"The highest ceiling that can be set here: what the website's memory, its plan and the server's PHP limits for customers allow, and never more than a fixed value. Empty when the limit cannot be raised."`
}

// AIHelpAutomaticBody turns it on, on again with other ceilings, or off.
type AIHelpAutomaticBody struct {
	On             *bool   `json:"on"`
	AIHelpRevision *uint64 `json:"ai_help_revision,omitempty" doc:"To turn it on: the ai_help_revision that was shown."`
	Memory         string  `json:"memory_limit,omitempty" doc:"The ceiling, at most the limit's most. A limit left out, or empty, is left alone."`
	Post           string  `json:"post_max_size,omitempty"`
	Run            string  `json:"max_execution_time,omitempty"`
	Input          string  `json:"max_input_time,omitempty"`
	Vars           string  `json:"max_input_vars,omitempty"`
}

func (b AIHelpAutomaticBody) ceilings() map[string]string {
	out := map[string]string{}
	for name, value := range map[string]string{"memory_limit": b.Memory, "post_max_size": b.Post, "max_execution_time": b.Run, "max_input_time": b.Input, "max_input_vars": b.Vars} {
		if value = strings.ToUpper(strings.TrimSpace(value)); value != "" {
			out[name] = value
		}
	}
	return out
}

type aiAutoInput struct {
	AccountID string `path:"account_id"`
}
type aiAutoSaveInput struct {
	AccountID string `path:"account_id"`
	Body      AIHelpAutomaticBody
}
type aiAutoOutput struct{ Body AIHelpAutomatic }

const (
	aiAutoMissing    = "This panel cannot keep which websites AI help may change by itself, so it changes none. The Sifruno service log says why: when its file is damaged, move it out of the way and restart Sifruno, then turn this on again where you want it."
	aiAutoOff        = "AI help is off, so this was not turned on. Turn AI help on under Settings, AI help, first."
	aiAutoStale      = "The AI help settings were saved again after this page loaded, so nothing was turned on: the service may be another one. Reload the page, read where the lines go, then turn it on again."
	aiAutoNotActive  = "This website is not active, so nothing was turned on. Resume it first."
	aiAutoNothing    = "Every ceiling is empty, so there is nothing AI help could raise. Enter a ceiling for at least one limit."
	aiAutoFull       = "This is on for 200 websites already, the most the panel looks after. Turn it off for one that no longer needs it, then try again."
	aiAutoRaising    = "AI help is raising a limit on this website just now, so nothing was saved. Wait a few minutes, reload the page, then try again."
	aiAutoUnwritable = "The panel could not write this down, so nothing was changed. Check that the server has free disk space, then try again."
	aiAutoLogUnread  = "The website's error log could not be read, so nothing was turned on: what is in it now must not be sent. Try again."
)

// aiAutoResults say what came of the last lines, each as a sentence.
var aiAutoResults = map[string]string{
	aiauto.ResultRaised:      "A limit was raised.",
	aiauto.ResultWaiting:     "PHP hit a limit again. Nothing was sent: a website has at most one raise in 24 hours.",
	aiauto.ResultCeiling:     "PHP hit a limit that is already at its ceiling, or that has none. Nothing was sent.",
	aiauto.ResultAsked:       "PHP hit a limit. Nothing was sent: the requests of the last 24 hours, this website's or the server's, are used up.",
	aiauto.ResultServer:      "PHP hit a limit. Nothing was sent: AI help raised 5 limits on this server in the last 24 hours, its most.",
	aiauto.ResultHour:        "PHP hit a limit. Nothing was sent: this server has asked AI help 20 times in the last hour, its most.",
	aiauto.ResultNoAnswer:    "The service was asked and gave no answer. Nothing was changed. Explain these errors, in the website's Logs, shows why.",
	aiauto.ResultNothing:     "The service was asked and suggested nothing that may be raised here. Nothing was changed.",
	aiauto.ResultNotChanged:  "A raise was suggested, but the website had changed or was busy. Nothing was changed.",
	aiauto.ResultInterrupted: "A raise was begun and did not come through. Nothing was changed.",
}

func registerAIHelpAutomatic(a huma.API, o Options) {
	// target is the website with its PHP settings, for an admin's own session.
	target := func(ctx context.Context, id string) (string, hostaccounts.Account, hostaccounts.PHPSettingsView, error) {
		none := hostaccounts.PHPSettingsView{}
		admin, err := aiHelpAdmin(ctx, o)
		if err != nil {
			return "", hostaccounts.Account{}, none, err
		}
		if o.AIHelpAuto == nil {
			return "", hostaccounts.Account{}, none, huma.Error503ServiceUnavailable(aiAutoMissing)
		}
		site, account, err := findWebsite(ctx, o, id)
		if err != nil {
			return "", account, none, err
		}
		if site.State == partlyDeleted {
			return "", account, none, huma.Error409Conflict(websitePartly)
		}
		service, ok := o.Accounts.(hostaccounts.PHPSettingsService)
		if !ok {
			return "", account, none, huma.Error503ServiceUnavailable(phpSettingsNotSetUp, phpSettingsNotSetUpNote)
		}
		view, err := service.PHPSettings(ctx, account.ID)
		if err != nil {
			return "", account, none, phpSettingsReadError(err, phpSettingsUnreadable)
		}
		return admin, account, view, nil
	}
	answer := func(account hostaccounts.Account, view hostaccounts.PHPSettingsView, settings aihelp.Settings) *aiAutoOutput {
		out := AIHelpAutomatic{AIHelpOn: settings.On(), AIHelpRevision: settings.Revision, Limits: []AIHelpAutomaticLimit{},
			EveryMinutes: int(alerts.Interval / time.Minute), AsksADay: aiauto.AsksPerSite}
		if settings.On() {
			out.Service, out.Local = settings.Host(), settings.Local()
		}
		site, _ := o.AIHelpAuto.store.Get(account.ID)
		if out.On = site.On; site.On {
			out.Since, out.By = site.Since.Format(time.RFC3339), site.By
		}
		if s := site.Stopped; s != nil {
			out.Stopped = &AIHelpAutomaticEvent{Said: aiAutoStopped(*s), At: s.At.Format(time.RFC3339)}
		}
		if l := site.Last; l != nil {
			out.Last = &AIHelpAutomaticEvent{Said: aiAutoResults[l.Result], At: l.At.Format(time.RFC3339)}
		}
		for _, at := range site.Asked {
			if time.Since(at) < aiauto.Day {
				out.AskedToday++
			}
		}
		now := aiHelpNow{current: map[string]string{}}.with(account, view)
		for _, name := range aiauto.Limits {
			limit := AIHelpAutomaticLimit{Name: name, Now: now.current[name], Most: aiAutoMost(o, account, view.MemoryMiB, name)}
			if site.On || site.Stopped != nil {
				limit.Ceiling = site.Ceilings[name]
			}
			out.Limits = append(out.Limits, limit)
		}
		return &aiAutoOutput{Body: out}
	}

	huma.Register(a, huma.Operation{OperationID: "get-website-ai-help-automatic", Method: http.MethodGet, Path: aiAutoRoute, SkipValidateParams: true,
		Summary:     "Whether AI help may raise a website's PHP limits by itself",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). Answers where the log lines would go, how far each limit may be raised, and why it stopped, if it did. Sends nothing."},
		func(ctx context.Context, in *aiAutoInput) (*aiAutoOutput, error) {
			_, account, view, err := target(ctx, in.AccountID)
			if err != nil {
				return nil, err
			}
			settings, err := o.AIHelp.Read()
			if err != nil {
				return nil, aiHelpSettingsError(o, err)
			}
			return answer(account, view, settings), nil
		})

	huma.Register(a, huma.Operation{OperationID: "set-website-ai-help-automatic", Method: http.MethodPost, Path: aiAutoRoute, MaxBodyBytes: 1024, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary: "Let AI help raise a website's PHP limits by itself, or stop it",
		Description: "An admin's own session only, with Origin and the CSRF header. on: true, with the ai_help_revision that was shown and a ceiling for each limit that may be raised, agrees to this: from now on, new lines of the website's error log in which PHP says that it hit one of these limits are sent to the saved service, cleaned the same way as a preview, with nobody reading them first; and a limit may be raised up to its ceiling with nobody pressing a button. " +
			"At most 3 requests and one raise in 24 hours for a website, and 20 requests and 5 raises for the server. What the log holds already is never sent. AI help off, a newer AI help setting, a website that is not active, that changed meanwhile or on which a limit is being raised: 409. A ceiling that is too high or not a value of its limit: 422. on: false ends it. Nothing is sent by this request."},
		func(ctx context.Context, in *aiAutoSaveInput) (*aiAutoOutput, error) {
			admin, account, view, err := target(ctx, in.AccountID)
			if err != nil {
				return nil, err
			}
			if in.Body.On == nil {
				return nil, huma.Error422UnprocessableEntity("The request needs on, true or false.")
			}
			settings, err := o.AIHelp.Read()
			if !*in.Body.On {
				noteActivityVariant(ctx, "off")
				if err := o.AIHelpAuto.store.TurnOff(account.ID); err != nil {
					return nil, huma.Error503ServiceUnavailable(aiAutoUnwritable)
				}
				return answer(account, view, settings), nil
			}
			noteActivityVariant(ctx, "on")
			switch {
			case err != nil:
				return nil, aiHelpSettingsError(o, err)
			case !settings.On():
				return nil, huma.Error409Conflict(aiAutoOff)
			case in.Body.AIHelpRevision == nil || *in.Body.AIHelpRevision != settings.Revision:
				return nil, huma.Error409Conflict(aiAutoStale)
			case account.State != "active":
				return nil, huma.Error409Conflict(aiAutoNotActive)
			case view.Revision != account.Revision:
				return nil, huma.Error409Conflict(websiteStale)
			}
			ceilings := in.Body.ceilings()
			if len(ceilings) == 0 {
				return nil, huma.Error422UnprocessableEntity(aiAutoNothing, &huma.ErrorDetail{Location: "body.memory_limit", Message: aiAutoNothing})
			}
			problems := []error{}
			for _, name := range aiauto.Limits {
				value, named := ceilings[name]
				if !named {
					continue
				}
				said := ""
				most := aiAutoMost(o, account, view.MemoryMiB, name)
				if wrong := hostaccounts.CheckPHPSettingsInput([]hostaccounts.PHPSettingInput{{Name: name, Value: value}}, view.MemoryMiB); most == "" {
					said = name + " cannot be raised on this website, so leave its ceiling empty."
				} else if len(wrong) > 0 {
					said = wrong[0].Message
				} else if hostaccounts.PHPSettingOver(name, value, most) {
					said = "The ceiling of " + name + " can be at most " + most + " here."
				}
				if said != "" {
					problems = append(problems, &huma.ErrorDetail{Location: "body." + name, Message: said, Value: value})
				}
			}
			if len(problems) > 0 {
				return nil, huma.Error422UnprocessableEntity("Nothing was turned on: "+strconv.Itoa(len(problems))+" of the ceilings cannot be used here. Correct what is marked, then try again.", problems...)
			}
			tools, ok := o.Accounts.(hostaccounts.SiteToolsService)
			if !ok {
				return nil, huma.Error503ServiceUnavailable(siteToolsMissing)
			}
			tail, err := tools.SiteLog(ctx, account.ID, "error")
			if err != nil {
				return nil, siteToolsReadError(err, aiAutoLogUnread)
			}
			noteActivityID(ctx, "service", serviceName(settings))
			// Changed by a person or by AI help since it was read above: the
			// next look would take what was read for the website as it is, and
			// stop.
			was, _ := o.AIHelpAuto.store.Get(account.ID)
			if again, err := o.Accounts.(hostaccounts.PHPSettingsService).PHPSettings(ctx, account.ID); err != nil {
				return nil, phpSettingsReadError(err, phpSettingsUnreadable)
			} else if again.Revision != view.Revision {
				return nil, huma.Error409Conflict(websiteStale)
			}
			agreed := aiauto.Agreement{Domain: account.Domain, By: admin, Service: settings.Host(), Revision: settings.Revision, Ceilings: ceilings}
			switch err := o.AIHelpAuto.store.TurnOn(account.ID, agreed, was, aiAutoPanel(view), tail.Lines); {
			case errors.Is(err, aiauto.ErrBegun):
				return nil, huma.Error409Conflict(aiAutoRaising)
			case errors.Is(err, aiauto.ErrFull):
				return nil, huma.Error409Conflict(aiAutoFull)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(aiAutoUnwritable)
			}
			// Settings saved, or this admin removed, while it was being
			// turned on.
			if e, ok := o.AIHelpAuto.store.Get(account.ID); ok {
				o.AIHelpAuto.mayAct(account.ID, e.Turn)
			}
			return answer(account, view, settings), nil
		})
}

// WebsitePHPRaised is a limit AI help raised by itself and nobody changed
// since.
type WebsitePHPRaised struct {
	Name       string                   `json:"name"`
	From       string                   `json:"from"`
	To         string                   `json:"to"`
	At         string                   `json:"at" doc:"RFC 3339."`
	Because    string                   `json:"because" doc:"What PHP wrote in the website's error log."`
	Also       string                   `json:"also,omitempty" doc:"What else was saved with the raise: a memory_limit above the website's memory cannot be sent again, so that memory was saved in its place."`
	CanPutBack bool                     `json:"can_put_back" doc:"Whether this session may put it back, as an admin's own, and the website's other settings allow it now."`
	NoWayBack  string                   `json:"no_way_back,omitempty" doc:"For an admin's own session without can_put_back: why the raise cannot be undone by itself any more, and what to do instead."`
	PutBack    []WebsitePHPSettingInput `json:"put_back" doc:"With can_put_back: the settings that undo it, which this route takes with the revision answered here. Empty otherwise, and when undoing it leaves nothing set."`
}

// raised is what AI help raised on a website and is still so, one per limit:
// the newest. A customer sees that it happened; only an admin is given what
// puts it back.
func (a *AIHelpAuto) raised(ctx context.Context, view hostaccounts.PHPSettingsView) []WebsitePHPRaised {
	out := []WebsitePHPRaised{}
	if a == nil {
		return out
	}
	site, _ := a.store.Get(view.AccountID)
	panel := aiAutoPanel(view)
	p, admitted := requestPrincipal(ctx)
	for _, c := range slices.Backward(site.Changes) {
		if c.Undone || panel[c.Setting] != c.To || slices.ContainsFunc(out, func(r WebsitePHPRaised) bool { return r.Name == c.Setting }) {
			continue
		}
		r := WebsitePHPRaised{Name: c.Setting, From: c.From, To: c.To, At: c.At.Format(time.RFC3339), Because: aiauto.Said(c.Setting, c.From), Also: aiAutoMemorySaid(c), PutBack: []WebsitePHPSettingInput{}}
		if admitted && !p.Restricted() && p.TokenID == "" {
			back := []hostaccounts.PHPSettingInput{}
			for _, name := range hostaccounts.PHPSettingNames {
				value := panel[name]
				if name == c.Setting {
					value = c.Before
				}
				// Saved when the website had more memory: what it has now is
				// all it gets, and all the route takes.
				if most := hostaccounts.MemoryLimitMax(view.MemoryMiB); name == "memory_limit" && value != "" && hostaccounts.PHPSettingOver(name, value, most) {
					value = most
				}
				if value != "" {
					back = append(back, hostaccounts.PHPSettingInput{Name: name, Value: value})
				}
			}
			// A setting changed since can stand in the way, and then the
			// route would refuse the set each time.
			if wrong := hostaccounts.CheckPHPSettingsInput(back, view.MemoryMiB); len(wrong) > 0 {
				r.NoWayBack = "This raise cannot be put back by itself any more: " + wrong[0].Message + " Change it in the PHP settings instead."
			} else {
				r.CanPutBack = true
				for _, s := range back {
					r.PutBack = append(r.PutBack, WebsitePHPSettingInput(s))
				}
			}
		}
		out = append(out, r)
	}
	return out
}
