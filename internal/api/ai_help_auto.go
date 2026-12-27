package api

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/aiauto"
	"sifruno/internal/aihelp"
	"sifruno/internal/alerts"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/logclean"
	"sifruno/internal/operator"
	"sifruno/internal/plans"
	"sifruno/internal/sitebackups"
)

// AI help that raises a website's PHP limits by itself. An admin turns it on
// for one website (ai_help_auto_routes.go); internal/aiauto keeps what was
// agreed to and the bounds. This is the only place where a model's answer
// leads to a change that no person looked at first.
//
// Who it acts as. No session is behind this work, so it makes no
// operator.Principal and borrows nobody's: the account service and Activity
// are told aiAutoActor. Its right is the entry an admin left for one website,
// and mayAct asks before each step whether that still holds. The change goes
// through the php-settings route's own functions (phpSettingsToChange,
// setPHPSettings), so whatever stops a person's change stops this one.
//
// Who writes the log. Strangers do. Whether to go on is decided by plain code
// (aiauto.Hits), and the model's answer is used for one thing: a number, for a
// limit the new lines named, that code then holds to every bound. So a line
// somebody planted can cost a few requests a day and raise a limit under the
// admin's ceiling. It cannot choose another setting or another website.
//
// When it runs. The alerts' timer wakes it (Check), so there is no second one;
// the work is done beside the alerts, which a slow service must not hold up.

// aiAutoActor is who the account service and Activity are told.
const aiAutoActor = "ai-help"

const (
	aiAutoReason = "PHP limit raised by AI help, which an admin turned on for this website"
	// aiAutoLines is the most log lines one request holds.
	aiAutoLines = 20
	// aiAutoPlace is the one-at-a-time place of this work beside the admins'
	// (aiHelpState.begin): no admin's name has a space.
	aiAutoPlace = "ai help"
	// aiAutoTold is how long the alerts say that a limit was raised: as long
	// as the website is left alone after it.
	aiAutoTold = aiauto.Day
	// aiAutoUnsure is how long a change that was begun, and is not seen, may
	// still be on its way.
	aiAutoUnsure = websiteChangeLimit + time.Minute
)

// aiAutoCeilings are the highest values offered as a ceiling: what a large
// shop needs, not all a server has.
var aiAutoCeilings = map[string]string{
	"memory_limit": "512M", "post_max_size": "128M", "max_execution_time": "300", "max_input_time": "300", "max_input_vars": "5000",
}

// AIHelpAuto does the work. New gives it the panel's options; until then, and
// without them, it does nothing.
type AIHelpAuto struct {
	store    *aiauto.Store
	home     sitebackups.HomeCheck
	homeWait time.Duration
	log      func(string)
	woken    chan struct{}
	looked   map[string]time.Time

	o      Options
	client *aihelp.Client
	sends  *aiHelpState
}

// NewAIHelpAuto makes it from its list. home asks for a website's home page.
func NewAIHelpAuto(store *aiauto.Store, home sitebackups.HomeCheck, log func(string)) *AIHelpAuto {
	return &AIHelpAuto{store: store, home: home, homeWait: 5 * time.Second, log: log, woken: make(chan struct{}, 1), looked: map[string]time.Time{}}
}

// attach gives it what the routes have, the count of requests an hour among
// it.
func (a *AIHelpAuto) attach(o Options, client *aihelp.Client, sends *aiHelpState) {
	a.o, a.client, a.sends = o, client, sends
}

func (a *AIHelpAuto) ready() bool {
	return a.sends != nil && a.o.AIHelp != nil && a.o.Operator != nil && a.o.Accounts != nil && a.o.Wizard != nil
}

// Run looks at the websites each time the alerts' timer wakes it, until ctx
// ends.
func (a *AIHelpAuto) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.woken:
			a.round(ctx)
		}
	}
}

// Check is its part of the alerts: what it did, and the call to look again.
func (a *AIHelpAuto) Check() alerts.Check { return aiAutoCheck{a} }

type aiAutoCheck struct{ auto *AIHelpAuto }

func (aiAutoCheck) Kind() string { return alerts.KindAIHelp }

func (c aiAutoCheck) Run(_ context.Context, now time.Time) ([]alerts.Finding, error) {
	select {
	case c.auto.woken <- struct{}{}:
	default: // the last look is not finished
	}
	return aiAutoFindings(c.auto.store.All(), now), nil
}

// round looks at every website it is on for. One of them at most leads to a
// request, so a round is short, the service is asked at most every few minutes,
// and the button's share of the hour is never used up.
func (a *AIHelpAuto) round(ctx context.Context) {
	sites := a.store.All()
	if len(sites) == 0 || !a.ready() {
		return
	}
	for id := range sites {
		a.tell(id)
	}
	accounts, err := a.o.Accounts.List(ctx)
	if err != nil {
		return // nothing is known, so nothing is done
	}
	there := map[string]bool{}
	for _, account := range accounts {
		there[account.ID] = true
	}
	ids := []string{}
	for id, site := range sites {
		switch {
		case !there[id]: // deleted
			if err := a.store.Drop(id); err != nil {
				a.log("AI help by itself: " + err.Error())
			}
			delete(a.looked, id)
		case site.On || site.Pending != nil:
			ids = append(ids, id)
		}
	}
	// The one that waited longest first.
	slices.SortFunc(ids, func(x, y string) int { return cmp.Or(a.looked[x].Compare(a.looked[y]), strings.Compare(x, y)) })
	asked := false
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if a.look(ctx, id, !asked) {
			asked = true
		}
	}
	if err := a.store.Flush(); err != nil {
		a.log("AI help by itself: what the last look found was not kept: " + err.Error())
	}
}

// mayAct is its right to go on with a website: an admin turned it on and
// nobody turned it off, AI help is on with the settings that admin agreed to,
// and the admin is still one. When that has ended, it is turned off there.
func (a *AIHelpAuto) mayAct(id string, turn uint64) (aihelp.Settings, bool) {
	site, ok := a.store.Get(id)
	if !ok || !site.On || site.Turn != turn {
		return aihelp.Settings{}, false
	}
	settings, err := a.o.AIHelp.Read()
	why := ""
	switch {
	case err != nil || !settings.On():
		why = aiauto.StopOff
	case settings.Revision != site.Revision || settings.Host() != site.Service:
		why = aiauto.StopService
	case !a.o.Operator.StillReaches(operator.Principal{Admin: site.By, AccessKey: site.By == ""}, id):
		why = aiauto.StopAdmin
	default:
		return settings, true
	}
	a.stop(id, turn, why, "")
	return aihelp.Settings{}, false
}

// settingsSaved ends it wherever the saved AI help settings are not the ones
// an admin agreed to, now and not at the next look.
func (a *AIHelpAuto) settingsSaved() {
	if a == nil || !a.ready() {
		return
	}
	for id, site := range a.store.All() {
		if site.On {
			a.mayAct(id, site.Turn)
		}
	}
}

func (a *AIHelpAuto) stop(id string, turn uint64, why, setting string) {
	if a.store.Stop(id, turn, why, setting) {
		a.record(id, activitylog.Entry{Operation: "set-website-ai-help-automatic", Route: aiAutoRoute, Variant: "stopped", IDs: map[string]string{"why": why}})
	}
}

// changedByHand is told of every change a person made to a website's PHP
// settings, on its page or through the API.
func (a *AIHelpAuto) changedByHand(id string, settings []hostaccounts.PHPSettingInput) {
	if a == nil {
		return
	}
	panel := map[string]string{}
	for _, s := range settings {
		panel[s.Name] = strings.ToUpper(s.Value)
	}
	a.byHand(id, panel)
}

func (a *AIHelpAuto) byHand(id string, panel map[string]string) {
	if a.store.Hand(id, panel) {
		a.record(id, activitylog.Entry{Operation: "set-website-ai-help-automatic", Route: aiAutoRoute, Variant: "stopped", IDs: map[string]string{"why": aiauto.StopHand}})
	}
}

// record writes one line in Activity, as done by AI help.
func (a *AIHelpAuto) record(id string, e activitylog.Entry) {
	if a.o.Activity == nil {
		return
	}
	site, _ := a.store.Get(id)
	e.At, e.Actor, e.Method, e.Status = time.Now(), aiAutoActor, http.MethodPost, http.StatusOK
	e.IDs["account_id"], e.IDs["domain"] = id, site.Domain
	a.o.Activity.Record(e)
}

// aiAutoPanel is what is set on a website's page, by name, as it was saved: a
// memory_limit may be above the memory the website has now.
func aiAutoPanel(view hostaccounts.PHPSettingsView) map[string]string {
	out := map[string]string{}
	for _, s := range view.Panel {
		out[s.Name] = strings.ToUpper(s.Value)
	}
	return out
}

// aiAutoMemorySaid says that a raise saved another memory_limit too, the one
// thing it changes beside its own limit. "" when it did not.
func aiAutoMemorySaid(c aiauto.Change) string {
	if c.Memory == "" {
		return ""
	}
	return "memory_limit was saved as " + c.Memory + ", more than this website's memory. It is now saved as that memory, which is what PHP had already."
}

// busy reports a backup, a restore or a WordPress update of the website. The
// account service refuses a change while anything of its own is pending.
func (a *AIHelpAuto) busy(id string) bool {
	return a.o.Backups != nil && a.o.Backups.Site(id).Running != nil
}

// look goes through one website, and reports whether the service was asked.
// With mayAsk false it settles and checks what there is, and leaves the log for
// the next round.
func (a *AIHelpAuto) look(ctx context.Context, id string, mayAsk bool) (asked bool) {
	entry, ok := a.store.Get(id)
	if !ok {
		return false
	}
	service, okPHP := a.o.Accounts.(hostaccounts.PHPSettingsService)
	tools, okLog := a.o.Accounts.(hostaccounts.SiteToolsService)
	if !okPHP || !okLog {
		return false
	}
	site, account, err := findWebsite(ctx, a.o, id)
	if err != nil || site.State == partlyDeleted {
		return false
	}
	if account.State != "active" {
		// Suspended: nothing is read or sent, and what the log has by the
		// time it is back is old.
		a.store.Pause(id)
		return false
	}
	view, err := service.PHPSettings(ctx, id)
	if err != nil || view.Revision != account.Revision {
		return false
	}
	if entry.Pending != nil {
		a.settle(ctx, id, entry, view)
		return false
	}
	settings, may := a.mayAct(id, entry.Turn)
	if !may {
		return false
	}
	// Compared too, for a change that did not come through the panel's route.
	if !maps.Equal(aiAutoPanel(view), entry.Panel) {
		a.byHand(id, aiAutoPanel(view))
		return false
	}
	if !mayAsk || a.busy(id) {
		return false
	}
	tail, err := tools.SiteLog(ctx, id, "error")
	if err != nil {
		return false
	}
	a.looked[id] = time.Now()
	now := aiHelpNow{current: map[string]string{}}.with(account, view)
	hits := aiauto.Hits(a.store.Look(id, entry.Turn, site.Domain, tail.Lines), now.current)
	if len(hits) == 0 {
		return false
	}
	// The highest value of each limit that was hit and may go higher.
	room := map[string]string{}
	for _, h := range hits {
		if entry.Raises(h.Setting) >= aiauto.RaisesPerLimit {
			a.stop(id, entry.Turn, aiauto.StopStillHit, h.Setting)
			return false
		}
		most := aiAutoMost(a.o, account, view.MemoryMiB, h.Setting)
		if ceiling := entry.Ceilings[h.Setting]; ceiling == "" || most == "" {
			continue
		} else if hostaccounts.PHPSettingOver(h.Setting, most, ceiling) {
			most = ceiling
		}
		if hostaccounts.PHPSettingOver(h.Setting, most, now.current[h.Setting]) {
			room[h.Setting] = most
		}
	}
	if len(room) == 0 {
		a.store.Result(id, entry.Turn, aiauto.ResultCeiling)
		return false
	}
	lines := []string{}
	for _, h := range hits {
		if room[h.Setting] != "" {
			lines = append(lines, h.Line)
		}
	}
	return a.ask(ctx, id, entry.Turn, settings, site, view, now, lines[max(len(lines)-aiAutoLines, 0):], room)
}

// ask sends the lines, once, and makes the one change the answer may lead to.
func (a *AIHelpAuto) ask(ctx context.Context, id string, turn uint64, settings aihelp.Settings, site Website, view hostaccounts.PHPSettingsView, now aiHelpNow, lines []string, room map[string]string) bool {
	cleaned := logclean.Excerpt(lines, aiHelpNames(site))
	if len(cleaned) == 0 {
		return false
	}
	if a.sends.full() {
		a.store.Result(id, turn, aiauto.ResultHour)
		return false
	}
	// Written down first, with the lines that were seen: a panel that stops
	// from here on has asked, and does not ask about them again.
	var bound aiauto.Bound
	if err := a.store.Ask(id, turn); errors.As(err, &bound) {
		a.store.Result(id, turn, string(bound))
		return false
	} else if err != nil {
		a.log("AI help by itself: nothing was sent: " + err.Error())
		return false
	}
	end, err := a.sends.begin(aiAutoPlace, true)
	if err != nil {
		a.store.Result(id, turn, aiauto.ResultHour)
		return false
	}
	defer end()
	names := slices.Sorted(maps.Keys(room))
	tag := "suggest-" + randomHex()[:16]
	answer, err := a.client.Ask(ctx, settings, aiHelpText(site, now, tag, cleaned, names))
	if err != nil {
		a.store.Result(id, turn, aiauto.ResultNoAnswer)
		return true
	}
	suggested := slices.DeleteFunc(answer.Suggestions(tag), func(s aihelp.Suggestion) bool {
		return room[s.Name] == "" || hostaccounts.PHPSettingOver(s.Name, s.Value, room[s.Name])
	})
	// Checked against the website as it is now, as one a person is offered
	// is; and only while that is still the website that was read.
	offered := slices.DeleteFunc(aiHelpSuggest(ctx, a.o, id, suggested), func(s AIHelpSuggestion) bool { return s.Revision != view.Revision })
	if len(offered) == 0 {
		a.store.Result(id, turn, aiauto.ResultNothing)
		return true
	}
	a.raise(ctx, id, turn, view.Revision, offered[0])
	return true
}

// raise makes one change, the way the php-settings route makes a person's.
func (a *AIHelpAuto) raise(ctx context.Context, id string, turn, revision uint64, s AIHelpSuggestion) {
	service := a.o.Accounts.(hostaccounts.PHPSettingsService)
	site, account, err := findWebsite(ctx, a.o, id)
	if err != nil || site.State == partlyDeleted || a.busy(id) {
		a.store.Result(id, turn, aiauto.ResultNotChanged)
		return
	}
	view, err := phpSettingsToChange(ctx, service, account, revision)
	settings := make([]hostaccounts.PHPSettingInput, len(s.Settings))
	for i, in := range s.Settings {
		settings[i] = hostaccounts.PHPSettingInput{Name: in.Name, Value: in.Value}
	}
	if err != nil || len(hostaccounts.CheckPHPSettingsInput(settings, view.MemoryMiB)) > 0 {
		a.store.Result(id, turn, aiauto.ResultNotChanged)
		return
	}
	panel, set := aiAutoPanel(view), map[string]string{}
	for _, in := range settings {
		set[in.Name] = strings.ToUpper(in.Value)
	}
	change := aiauto.Change{Setting: s.Setting, From: s.From, To: strings.ToUpper(s.To), Before: panel[s.Setting], Set: set, Revision: revision}
	if s.Setting != "memory_limit" && set["memory_limit"] != panel["memory_limit"] {
		change.Memory = panel["memory_limit"]
	}
	before, beforeErr := a.home(ctx, site.Domain)
	// Asked last, after everything that takes time. A panel that is stopping
	// begins nothing.
	if _, may := a.mayAct(id, turn); !may || ctx.Err() != nil {
		return
	}
	if err := a.store.Begin(id, turn, change); err != nil {
		var bound aiauto.Bound
		if errors.As(err, &bound) {
			a.store.Result(id, turn, string(bound))
		} else {
			a.log("AI help by itself: nothing was changed: " + err.Error())
		}
		return
	}
	switch _, err := setPHPSettings(ctx, service, account, settings, aiAutoReason, aiAutoActor); {
	case errors.Is(err, hostaccounts.ErrConflict), errors.Is(err, hostaccounts.ErrInvalid), errors.Is(err, hostaccounts.ErrNotFound), errors.Is(err, hostaccounts.ErrWebRejected):
		a.store.Failed(id, aiauto.ResultNotChanged)
		return
	case err != nil:
		// No clear answer: it may have been made. The next look reads which
		// from the website itself (settle). It is not asked for again.
		return
	}
	a.told(id)
	if !sitebackups.HomeUp(before, beforeErr) || a.answers(ctx, site.Domain) || ctx.Err() != nil {
		return
	}
	a.stop(id, turn, aiauto.StopDown, change.Setting)
}

// told ends a change that is made: the record, then Activity.
func (a *AIHelpAuto) told(id string) {
	if _, ok := a.store.Done(id); !ok {
		a.log("AI help by itself: a change could not be written down as made; the next look does it")
		return
	}
	a.tell(id)
}

// tell writes Activity's line for each change that has none. The mark that it
// has one comes after the line is written, so a panel that stops in between
// writes it again at its next look: two lines for one raise, and never none.
func (a *AIHelpAuto) tell(id string) {
	site, _ := a.store.Get(id)
	untold := slices.DeleteFunc(site.Changes, func(c aiauto.Change) bool { return c.Told })
	if len(untold) == 0 {
		return
	}
	for _, c := range untold {
		ids := map[string]string{"setting": c.Setting, "from": c.From, "to": c.To}
		if c.Memory != "" {
			ids["memory"] = c.Memory
		}
		a.record(id, activitylog.Entry{Operation: "set-website-php-settings", Route: phpSettingsRoute, Variant: "raised", IDs: ids})
	}
	a.o.Activity.Sync()
	if err := a.store.Told(id); err != nil {
		a.log("AI help by itself: the panel could not write down that Activity has its line; the next look writes it again: " + err.Error())
	}
}

// settle finds out what became of a change that was begun and not heard of
// again: the panel stopped, or the account service did not answer. It reads,
// and changes nothing.
func (a *AIHelpAuto) settle(ctx context.Context, id string, entry aiauto.Site, view hostaccounts.PHPSettingsView) {
	pending := *entry.Pending
	switch {
	case view.Revision > pending.Revision && aiAutoPanel(view)[pending.Setting] == pending.To:
		// It was made. What a person has changed beside it since, the next
		// look sees.
		a.told(id)
	case view.Revision > pending.Revision:
		// Something else changed the website first, so the account service
		// refused this change. Whose settings these are the next look asks.
		a.store.Failed(id, aiauto.ResultNotChanged)
	case time.Since(pending.At).Abs() > aiAutoUnsure: // either way: the clock may have been put back
		a.store.Failed(id, aiauto.ResultInterrupted)
	}
}

// answers asks for the home page after a change, a few times: PHP starts anew.
func (a *AIHelpAuto) answers(ctx context.Context, domain string) bool {
	for try := range 3 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(a.homeWait):
			}
		}
		if sitebackups.HomeUp(a.home(ctx, domain)) {
			return true
		}
	}
	return false
}

// aiAutoMost is the highest value a limit may be raised to on a website: the
// one offered as a ceiling, held to the website's memory and plan and to the
// highest value the server's PHP limits let a customer set. "" when it may not
// be raised, or when one of these cannot be read.
func aiAutoMost(o Options, account hostaccounts.Account, memoryMiB int, name string) string {
	most := aiAutoCeilings[name]
	hold := func(limit string) {
		if limit != "" && hostaccounts.PHPSettingOver(name, most, limit) {
			most = limit
		}
	}
	if o.PHPLimits != nil {
		saved, err := o.PHPLimits.Read()
		if err != nil {
			return ""
		}
		hold(saved.Limits[name])
	}
	if name == "memory_limit" {
		hold(hostaccounts.MemoryLimitMax(memoryMiB))
		list, unread := savedPlans(o)
		if unread && account.Plan != "" && account.Plan != "default" {
			return ""
		}
		if p, on := plans.Named(list, account.Plan); on {
			hold(hostaccounts.MemoryLimitMax(p.Limits.MemoryMiB))
		}
	}
	if len(hostaccounts.CheckPHPSettingsInput([]hostaccounts.PHPSettingInput{{Name: name, Value: most}}, memoryMiB)) > 0 {
		return ""
	}
	return most
}

// aiAutoStopped says why it stopped, in a sentence or two.
func aiAutoStopped(s aiauto.Stop) string {
	switch s.Why {
	case aiauto.StopOff:
		return "It stopped because AI help was turned off, or its settings could not be read. Nothing is sent any more."
	case aiauto.StopService:
		return "It stopped because the AI help settings were saved again, and you agreed to the ones before. Turn it on again to agree to the service as it is now."
	case aiauto.StopHand:
		return "It stopped because this website's PHP settings were changed by somebody other than AI help. Turn it on again to go on from the settings as they are now."
	case aiauto.StopAdmin:
		return "It stopped because the admin who turned it on cannot sign in here now: they were removed, or their sign-in was reset. Any admin can turn it on again."
	case aiauto.StopStillHit:
		return "It stopped because the website ran into " + s.Setting + " again after it was raised 3 times. A higher limit does not solve this: look for the program or plugin the error log names."
	case aiauto.StopDown:
		return "It stopped because the home page answered before " + s.Setting + " was raised and did not answer after it. Open the website, and press Put it back if the raise is the cause."
	}
	return "It stopped."
}

// aiAutoFindings is what the alerts say: each limit raised in the last day,
// and each website where it gave up. What a person ended is on the website's
// page and in Activity, and is no news to anyone.
func aiAutoFindings(sites map[string]aiauto.Site, now time.Time) []alerts.Finding {
	out := []alerts.Finding{}
	for id, site := range sites {
		for _, c := range site.Changes {
			if c.Undone || now.Sub(c.At) >= aiAutoTold {
				continue
			}
			also := aiAutoMemorySaid(c)
			if also != "" {
				also += " "
			}
			out = append(out, alerts.Finding{Kind: alerts.KindAIHelp, Website: id,
				Key:    alerts.KindAIHelp + ":" + id + ":" + c.Setting + ":" + c.At.UTC().Format("20060102T150405"),
				Title:  "AI help raised " + c.Setting + " on " + site.Domain + " from " + c.From + " to " + c.To,
				Detail: "The website's error log said \"" + aiauto.Said(c.Setting, c.From) + "\". No person made this change. " + also + "Open the website, and press Put it back in its PHP settings if it should not stay. This goes away by itself after a day.",
			})
		}
		if s := site.Stopped; s != nil && (s.Why == aiauto.StopStillHit || s.Why == aiauto.StopDown) {
			until := " This stays until an admin turns it on again or off."
			if s.Why == aiauto.StopDown {
				until = " This stays until the limit is put back, or an admin turns it on again or off."
			}
			out = append(out, alerts.Finding{Kind: alerts.KindAIHelp, Website: id, Key: alerts.KindAIHelp + ":" + id + ":stopped",
				Title: "AI help stopped raising PHP limits on " + site.Domain, Detail: aiAutoStopped(*s) + until})
		}
	}
	slices.SortFunc(out, func(a, b alerts.Finding) int { return strings.Compare(a.Key, b.Key) })
	return out
}
