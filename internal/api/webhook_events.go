package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/sitebackups"
	"sifruno/internal/webhooks"
	"sifruno/internal/wizard"
)

// Where the event webhooks (internal/webhooks) get their events from. What is
// done when its request is answered comes from the request gate, beside the
// record of changes (activityRecorder): eventTable maps the operation. What a
// request only starts comes from the job when it ends: a website's creation
// (websiteMade) and a backup or restore (backupEnded). A change a billing
// system makes through the WHM API does not pass the gate's record
// (EventAccounts).
//
// None of it can fail or hold up the change it tells of: the look-ups read
// what is in memory, and Record queues in memory.

// eventRule is an event of an operation; when is the kind of it that the
// event is for: the activity variant, or for a customer's login "off" or
// "on".
type eventRule struct{ when, event string }

var (
	stateEvents         = []eventRule{{"suspended", webhooks.WebsiteSuspended}, {"active", webhooks.WebsiteResumed}}
	customerStateEvents = []eventRule{{"off", webhooks.CustomerTurnedOff}, {"on", webhooks.CustomerTurnedOn}}
)

var eventTable = map[string][]eventRule{
	"set-website-state":     stateEvents,
	"set-account-state":     stateEvents,
	"delete-website":        {{"", webhooks.WebsiteDeleted}},
	"delete-account":        {{"", webhooks.WebsiteDeleted}},
	"finish-account-delete": {{"", webhooks.WebsiteDeleted}},
	"create-account":        {{"", webhooks.WebsiteCreated}},
	"set-website-plan":      {{"", webhooks.WebsitePlanChanged}},
	"set-account-plan":      {{"", webhooks.WebsitePlanChanged}},

	"operator-create-customer":      {{"", webhooks.CustomerCreated}},
	"operator-my-customer-create":   {{"", webhooks.CustomerCreated}},
	"ensure-website-customer-login": {{"", webhooks.CustomerCreated}},
	"operator-customer-state":       customerStateEvents,
	"operator-my-customer-state":    customerStateEvents,
	"operator-delete-customer":      {{"", webhooks.CustomerRemoved}},
	"operator-my-customer-delete":   {{"", webhooks.CustomerRemoved}},
}

// eventNote is what a change's handler adds for its event alone; it is not in
// the record of changes.
type eventNote struct {
	// unchanged: the request asked for what was so already.
	unchanged bool
	// despite is an event that happened although the request is answered with
	// an error (noteStateTook, noteSuspendedForDelete).
	despite string
	plan    string
	domain  string
}

func noteForEvent(ctx context.Context, set func(*eventNote)) {
	if n, _ := ctx.Value(activityNoteKey{}).(*activityNote); n != nil {
		n.mu.Lock()
		set(&n.event)
		n.mu.Unlock()
	}
}

// noteUnchanged says that the request changed nothing, so there is no event.
func noteUnchanged(ctx context.Context) { noteForEvent(ctx, func(n *eventNote) { n.unchanged = true }) }

// notePlan names the plan a website is on now; "" when it is on none.
func notePlan(ctx context.Context, name string) {
	noteForEvent(ctx, func(n *eventNote) { n.plan = name })
}

// noteStateTook looks, after a change of a website's state was answered with
// an error, whether the state changed all the same: a suspension stands when
// processes outlive it, and an answer may be lost. was is the account before.
func noteStateTook(ctx context.Context, o Options, accounts hostaccounts.Service, was hostaccounts.Account, state string) {
	if event := stateEvent(state); event != "" && o.Webhooks.Wanted(event) {
		if now, took := stateTook(ctx, accounts, was, state); took {
			noteActivityID(ctx, "domain", now.Domain)
			noteForEvent(ctx, func(n *eventNote) { n.despite = event })
		}
	}
}

// noteSuspendedForDelete says that a delete that did not go through left the
// website suspended.
func noteSuspendedForDelete(ctx context.Context) {
	noteForEvent(ctx, func(n *eventNote) { n.despite = webhooks.WebsiteSuspended })
}

func stateEvent(state string) string {
	for _, rule := range stateEvents {
		if rule.when == state {
			return rule.event
		}
	}
	return ""
}

// stateTook says whether the account has the state now and had another
// before, one change ago. It asks on a limit of its own, for the request's may
// be what ended.
func stateTook(ctx context.Context, accounts hostaccounts.Service, was hostaccounts.Account, state string) (hostaccounts.Account, bool) {
	if was.ID == "" || was.State == state {
		return hostaccounts.Account{}, false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	now := accountNow(ctx, accounts, was.ID)
	return now, now.State == state && now.Revision == was.Revision+1
}

// eventSource turns the gate's changes into events.
type eventSource struct {
	hooks  *webhooks.Service
	logins *operator.Manager
}

// wants: an address would be told of one of the operation's events.
func (s eventSource) wants(operation string) bool {
	for _, rule := range eventTable[operation] {
		if s.hooks.Wanted(rule.event) {
			return true
		}
	}
	return false
}

// eventBefore is what an event needs that its change may take away: whose
// website it is, and whether there is such a customer.
type eventBefore struct {
	customers          []string
	customer, disabled bool
}

func (s eventSource) before(operation string, ids map[string]string) (b eventBefore) {
	if s.wants(operation) {
		b.customers = s.logins.WebsiteCustomers(eventWebsiteID(ids))
		b.customer, b.disabled = s.logins.CustomerState(ids["username"])
	}
	return b
}

func eventWebsiteID(ids map[string]string) string {
	if id := ids["account_id"]; id != "" {
		return id
	}
	return ids["id"]
}

// after records the event of a change that was answered, if it has one.
func (s eventSource) after(operation string, ids map[string]string, variant string, status int, by string, note eventNote, before eventBefore) {
	rules := eventTable[operation]
	if note.despite != "" {
		rules = []eventRule{{variant, note.despite}}
	} else if status < 200 || status > 299 || note.unchanged || !s.wants(operation) {
		return
	}
	for _, rule := range rules {
		if website := strings.HasPrefix(rule.event, "website."); website && rule.when == variant {
			id := eventWebsiteID(ids)
			customers := before.customers
			if customers == nil { // one that was made just now
				customers = s.logins.WebsiteCustomers(id)
			}
			data := webhooks.Data{Website: &webhooks.Website{ID: id, Domain: note.domain}, Customers: customers, Plan: note.plan, By: by}
			if rule.event == webhooks.WebsiteCreated {
				data.Kind = "account"
			}
			s.hooks.Record(webhooks.Event{Type: rule.event, Data: data})
		} else if !website && s.customerEvent(rule, ids["username"], before) {
			s.hooks.Record(webhooks.Event{Type: rule.event, Data: webhooks.Data{Customer: ids["username"], By: by}})
		}
	}
}

// customerEvent says whether the event really happened to this login: the
// same routes work on a person a customer added, who is no customer, and take
// a login that is off already.
func (s eventSource) customerEvent(rule eventRule, username string, before eventBefore) bool {
	found, disabled := s.logins.CustomerState(username)
	switch rule.event {
	case webhooks.CustomerCreated:
		return found && !before.customer
	case webhooks.CustomerRemoved:
		return before.customer && !found
	case webhooks.CustomerTurnedOff:
		return before.customer && found && !before.disabled && disabled
	case webhooks.CustomerTurnedOn:
		return before.customer && found && before.disabled && !disabled
	}
	return false
}

// eventBy is who did it, in one of four kinds. A change an admin makes while
// viewing as a customer is the admin's.
func eventBy(p operator.Principal, actor string) string {
	switch {
	case p.TokenID != "":
		return webhooks.ByAPIToken
	case strings.HasPrefix(actor, "customer:"):
		return webhooks.ByCustomer
	case actor == "scheduler" || actor == "automatic" || actor == aiAutoActor:
		return webhooks.ByAutomatic
	}
	return webhooks.ByAdmin
}

// websiteMade is told by the wizard when a website is there.
func websiteMade(o Options) func(context.Context, wizard.Job) {
	return func(ctx context.Context, j wizard.Job) {
		if j.Result == nil || !o.Webhooks.Wanted(webhooks.WebsiteCreated) {
			return
		}
		kind := j.Kind
		switch {
		case j.CopyOf != nil:
			kind = "copy"
		case j.Kind == wizard.KindMigration:
			kind = "moved"
		}
		p, _ := requestPrincipal(ctx)
		o.Webhooks.Record(webhooks.Event{Type: webhooks.WebsiteCreated, Data: webhooks.Data{
			Website: &webhooks.Website{ID: j.Result.AccountID, Domain: j.Domain}, Customers: o.Operator.WebsiteCustomers(j.Result.AccountID), Kind: kind, By: eventBy(p, j.Actor)}})
	}
}

// backupEnded is told by the backups when one failed, and when a restore
// ended.
func backupEnded(o Options) func(context.Context, hostaccounts.Account, sitebackups.BackupResult) {
	return func(ctx context.Context, a hostaccounts.Account, r sitebackups.BackupResult) {
		event, restored := "", ""
		switch {
		case r.Kind == "backup" && r.Status != "succeeded":
			event = webhooks.BackupFailed
		case r.Kind == "restore" && r.Status == "succeeded":
			event, restored = webhooks.RestoreFinished, r.What
		case r.Kind == "restore":
			event = webhooks.RestoreFailed
		}
		if event == "" || !o.Webhooks.Wanted(event) {
			return
		}
		p, _ := requestPrincipal(ctx)
		o.Webhooks.Record(webhooks.Event{Type: event, Data: webhooks.Data{
			Website: &webhooks.Website{ID: a.ID, Domain: a.Domain}, Customers: o.Operator.WebsiteCustomers(a.ID), Restored: restored, By: eventBy(p, r.Actor)}})
	}
}

// EventAccounts is the account service for the WHM API (internal/whmapi),
// where a billing system makes, suspends and deletes accounts with a token of
// its own: it tells the event webhooks of each change that worked.
func EventAccounts(accounts hostaccounts.Service, hooks *webhooks.Service, logins *operator.Manager) hostaccounts.Service {
	return eventAccounts{accounts, hooks, logins}
}

type eventAccounts struct {
	hostaccounts.Service
	hooks  *webhooks.Service
	logins *operator.Manager
}

func (s eventAccounts) tell(event string, a hostaccounts.Account, customers []string, kind, plan string) {
	s.hooks.Record(webhooks.Event{Type: event, Data: webhooks.Data{Website: &webhooks.Website{ID: a.ID, Domain: a.Domain}, Customers: customers, Kind: kind, Plan: plan, By: webhooks.ByAPIToken}})
}

// at is the account as it is before a change, when an event needs that.
func (s eventAccounts) at(ctx context.Context, id string, events ...string) (was hostaccounts.Account) {
	if s.hooks.Wanted(events...) {
		was = accountNow(ctx, s.Service, id)
	}
	return was
}

func (s eventAccounts) Create(ctx context.Context, in hostaccounts.CreateInput, actor string) (hostaccounts.Account, error) {
	a, err := s.Service.Create(ctx, in, actor)
	if err == nil {
		s.tell(webhooks.WebsiteCreated, a, nil, "account", "")
	}
	return a, err
}

func (s eventAccounts) SetState(ctx context.Context, id string, in hostaccounts.StateInput, actor string) (hostaccounts.Account, error) {
	was := s.at(ctx, id, webhooks.WebsiteSuspended, webhooks.WebsiteResumed)
	a, err := s.Service.SetState(ctx, id, in, actor)
	now, changed := a, was.State != in.State
	if err != nil {
		now, changed = stateTook(ctx, s.Service, was, in.State)
	}
	if event := stateEvent(in.State); changed && event != "" {
		s.tell(event, now, s.logins.WebsiteCustomers(id), "", "")
	}
	return a, err
}

func (s eventAccounts) SetPlan(ctx context.Context, id string, in hostaccounts.PlanInput, actor string) (hostaccounts.Account, error) {
	was := s.at(ctx, id, webhooks.WebsitePlanChanged)
	a, err := s.Service.SetPlan(ctx, id, in, actor)
	if err == nil && was.Plan != a.Plan {
		s.tell(webhooks.WebsitePlanChanged, a, s.logins.WebsiteCustomers(id), "", planName(a.Plan))
	}
	return a, err
}

func (s eventAccounts) Delete(ctx context.Context, id string, in hostaccounts.DeleteInput, actor string) (hostaccounts.Account, error) {
	customers := s.logins.WebsiteCustomers(id)
	a, err := s.Service.Delete(ctx, id, in, actor)
	if err == nil {
		s.tell(webhooks.WebsiteDeleted, a, customers, "", "")
	}
	return a, err
}

// accountNow is the account of the list; empty when it is not there or the
// list cannot be read: then the event is sent, whether or not it was so
// before.
func accountNow(ctx context.Context, accounts hostaccounts.Service, id string) hostaccounts.Account {
	all, err := accounts.List(ctx)
	if err == nil {
		for _, a := range all {
			if a.ID == id {
				return a
			}
		}
	}
	return hostaccounts.Account{}
}

// planName is a plan for an event: "default" is an account that is on none.
func planName(plan string) string {
	if plan == "default" {
		return ""
	}
	return plan
}

// routeIDs are the values the address holds for a route's {names}.
func routeIDs(route string, r *http.Request) map[string]string {
	ids := map[string]string{}
	want, got := strings.Split(route, "/"), strings.Split(r.URL.Path, "/")
	if len(want) == len(got) {
		for i, segment := range want {
			if name, ok := strings.CutPrefix(segment, "{"); ok {
				ids[strings.TrimSuffix(strings.TrimSuffix(name, "}"), "...")] = got[i]
			}
		}
	}
	return ids
}
