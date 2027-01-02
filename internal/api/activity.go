package api

import (
	"context"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/activitylog"
	"sifruno/internal/operator"
	"sifruno/internal/wizard"
)

// Activity (internal/activitylog): the record of changes the panel
// admitted, who made each, and how it ended. The request gate (api.go)
// records; GET /api/v1/activity reads. Only an admin's own session reads:
// the record names every customer and website. A customer's session and an
// admin's viewing as a customer are refused (the customer table:
// adminOnly), and so is an API token (outside the token areas, tokenArea
// in sites.go).
//
// What an entry holds: when, the principal's actor as the gate has it,
// which admin or API token that is (the admin's username, the access key, or
// the token's ID and name), whether an API token sent it, the route's operation id (or its method
// and pattern), the values the address held for the pattern's {names}
// (activitylog.CleanID), and the status answered. A handler may add two
// kinds of fixed fact: an id the address does not hold (noteActivityID)
// and a variant word from activityVariants (noteActivityVariant). The ids
// handlers add today: "domain", the website's or account's domain as the
// server has it (findWebsite, a website's delete, the Hosting accounts
// routes) or as a create
// accepted it, so an entry still names a website that was deleted since;
// "account_id" for the account a create made; "name" and "user" for the
// database or database user a create made; "username" for the customer login
// that was made, given a website by a billing system, emailed a setup link or
// viewed as; "wordpress_user" and
// "wordpress_user_id" for who a website's WordPress was opened as; "server" and
// "server_domain" for another server of the Servers page and the website
// changed there; "request_id" for what a customer asked its host for, and its
// website's "account_id" in the answer's entry. Never a body, query string,
// header, cookie or CSRF value; so never a password, setup link, webhook
// address, file content or a file's path inside a website.

const activityPath = "/api/v1/activity"

func isActivityPath(p string) bool { return p == activityPath }

// ActivityEntry is one change as the Activity page shows it.
type ActivityEntry struct {
	ID        uint64            `json:"id" doc:"The entry's number; newer entries have higher numbers."`
	At        time.Time         `json:"at" doc:"When the panel answered, in UTC."`
	Actor     string            `json:"actor" doc:"Who: local-operator (an admin, or an API token), customer:<name>, admin:<name> as customer:<name>, automatic (the panel itself, when it deploys a new commit), or ai-help (the panel itself, when AI help raises a PHP limit on a website where an admin turned that on)."`
	Token     bool              `json:"token" doc:"Whether the change came with an API token rather than a signed-in session."`
	Admin     string            `json:"admin" doc:"The signed-in admin's username, also while viewing as a customer; empty for the access key, a token, a customer, and entries made before admins were named."`
	AccessKey bool              `json:"access_key" doc:"Whether the session was opened with the server's access key, which names nobody."`
	TokenID   string            `json:"token_id" doc:"The API token's ID (never the token); empty otherwise."`
	TokenName string            `json:"token_name" doc:"The API token's name when the change was made; empty otherwise."`
	Operation string            `json:"operation" doc:"The route's operation id, or its method and pattern when it has none."`
	Method    string            `json:"method"`
	Route     string            `json:"route" doc:"The route's pattern, with {names} where the address holds an id."`
	IDs       map[string]string `json:"ids" doc:"The ids the address held, by the pattern's names (account_id, username, name, ...), and any the change's handler added."`
	Variant   string            `json:"variant" doc:"A word that says which kind of this operation it was (suspended, active), when the operation has kinds; empty otherwise."`
	Address   string            `json:"address" doc:"The internet address a sign-in came from; empty for a change."`
	Status    int               `json:"status" doc:"The HTTP status answered."`
	Count     int               `json:"count" doc:"How many times this same change was made in a row; at is the latest and since the first."`
	Since     time.Time         `json:"since" doc:"When the first of count was made; the same as at when count is 1."`
	Skipped   int               `json:"skipped" doc:"Changes by this customer login before this one that were not listed: too many in a short time."`
}

type ActivityPage struct {
	Items      []ActivityEntry `json:"items" doc:"Newest first, at most limit."`
	NextCursor string          `json:"next_cursor" doc:"The cursor for the older entries; empty when there are none."`
}

type activityInput struct {
	Cursor   string `query:"cursor" doc:"next_cursor of the page before; empty for the newest."`
	Failed   bool   `query:"failed" doc:"Only changes that were refused or failed."`
	SignIns  bool   `query:"sign_ins" doc:"The record of sign-ins instead: who signed in, when, how and from which address. A refused sign-in is not in it."`
	Customer string `query:"customer" maxLength:"32" pattern:"^[a-z][a-z0-9._-]{2,31}$" doc:"Only what is about the customer with this username; empty for everyone. Of the changes: those made by its own login and by the people who sign in for it; those others (an admin, a reseller, an API token, the panel itself) made to one of these logins, also while viewing as it; and those anyone made to a website it has now, from before it had it too. Of the sign-ins: those of its own login and of its people. Logins and websites are the ones it has when asked. Making a website it has now with New website is among them too; a move of a website to this server starts without a name to find it by, so its start is not. Not included: a website it no longer has, a person it no longer has (but for what they did to its websites), what an earlier login of the same username did, unless it was to a website the customer has now, and making the login or starting to view as it when a release before 0.9.10 recorded that, without the name. 404 when no customer has this username, which a person who signs in for a customer is not."`
	Limit    int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"The most entries to answer, 1 to 200."`
}
type activityOutput struct{ Body ActivityPage }

const (
	activityUnavailable = "This panel was started without a place to keep the record of changes, so it cannot be shown. Restart Sifruno; if it keeps happening, check the Sifruno service log."
	activityAdminOnly   = "Only an admin of this server can see the record of changes, so nothing was shown. Sign in as an admin, then try again."
	activityBadCursor   = "The address asked for older changes in a form the panel does not know, so nothing was shown. Open Activity again from the menu."
	activityNoCustomer  = "No customer of this server has this username, so nothing was shown. The login may have been removed, or it is a person who signs in for a customer. Activity without a customer chosen lists everyone's changes."
	activityUnreadable  = "The record of changes could not be read: the panel could not open its files. Changes are still made. Check the Sifruno service log, then try again."
)

func registerActivity(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-activity", Method: http.MethodGet, Path: activityPath,
		Summary:     "Who changed what, and when",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). The changes the panel admitted, newest first, limit at a time (50 unless asked, at most 200); next_cursor asks for older ones, failed=true for only refused or failed ones, sign_ins=true for who signed in instead, which is a record of its own, and customer=<username> for only what is about one customer. All of them work together. Each page is full while there is more, and one request reads the record, at most 10000 entries, once. A change repeated in a row is one entry with a count. No body, query or header of a change is kept."},
		func(ctx context.Context, in *activityInput) (*activityOutput, error) {
			store := o.Activity
			if in.SignIns {
				store = o.SignIns
			}
			if store == nil {
				return nil, huma.Error503ServiceUnavailable(activityUnavailable)
			}
			// The second lock: the gate and the customer table already
			// refused anyone but an admin's own session.
			if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
				return nil, huma.Error403Forbidden(activityAdminOnly)
			}
			var before uint64
			if in.Cursor != "" {
				n, err := strconv.ParseUint(in.Cursor, 10, 64)
				if err != nil || n == 0 || len(in.Cursor) > 20 {
					return nil, huma.Error422UnprocessableEntity(activityBadCursor)
				}
				before = n
			}
			limit := in.Limit
			if limit < 1 || limit > activitylog.PageMax {
				limit = 50
			}
			query := activitylog.Query{Before: before, Failed: in.Failed, Limit: limit}
			if in.Customer != "" {
				// The name is only ever looked up among the customers' names.
				reach, found := o.Operator.CustomerReach(in.Customer)
				if !found {
					return nil, huma.Error404NotFound(activityNoCustomer)
				}
				about := activityAbout{logins: reach.Logins, websites: reach.Websites}
				if in.SignIns {
					query.Match = about.signIn
				} else {
					about.made = websitesMade(o.Wizard, reach.Websites)
					query.Match = about.change
				}
			}
			page, err := store.List(query)
			if err != nil {
				return nil, huma.Error503ServiceUnavailable(activityUnreadable)
			}
			out := ActivityPage{Items: make([]ActivityEntry, 0, len(page.Items))}
			for _, e := range page.Items {
				ids := e.IDs
				if ids == nil {
					ids = map[string]string{}
				}
				out.Items = append(out.Items, ActivityEntry{ID: e.Seq, At: e.At, Actor: e.Actor, Token: e.Token, Admin: e.Admin, AccessKey: e.AccessKey,
					TokenID: e.TokenID, TokenName: e.TokenName, Operation: e.Operation, Method: e.Method,
					Route: e.Route, IDs: ids, Variant: e.Variant, Address: e.Address, Status: e.Status, Count: e.Times(), Since: e.First(), Skipped: e.Skipped})
			}
			if page.Next != 0 {
				out.NextCursor = strconv.FormatUint(page.Next, 10)
			}
			return &activityOutput{Body: out}, nil
		})
}

// activityAbout picks the entries that are about one customer: who signs in
// for it, each with when that login was made, and its websites, sorted.
type activityAbout struct {
	logins   map[string]time.Time
	websites []string
	// made is when New website was asked for each of them, by the domain it
	// was asked for.
	made map[string]time.Time
}

// websiteCreates are the operations of New website. They answer before there
// is a hosting account to name, so an entry has the domain alone.
var websiteCreates = []string{"create-wordpress-website", "create-php-website", "create-app-website"}

// madeWithin is the longest from making a job to the entry of its request,
// which answers as soon as the job is saved.
const madeWithin = time.Minute

// websitesMade finds when New website was asked for each of the websites. One
// that came here another way is not in it.
func websitesMade(runner *wizard.Runner, websites []string) map[string]time.Time {
	made := map[string]time.Time{}
	if runner == nil {
		return made
	}
	for _, j := range runner.Succeeded() {
		if j.Result == nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, j.CreatedAt)
		if _, has := slices.BinarySearch(websites, j.Result.AccountID); has && err == nil {
			made[j.Domain] = at.Truncate(time.Second)
		}
	}
	return made
}

// login reports whether username was one of the customer's logins when e was
// recorded. An entry from before the login was made is about an earlier one
// that had the same name.
func (c activityAbout) login(username string, e activitylog.Entry) bool {
	made, found := c.logins[username]
	return found && !e.At.Before(made)
}

// signIn reports whether one of the customer's logins acted.
func (c activityAbout) signIn(e activitylog.Entry) bool {
	username, acted := strings.CutPrefix(e.Actor, "customer:")
	return acted && c.login(username, e)
}

// change reports whether one of the customer's logins made the change, or it
// was made to one of them or to one of its websites, by whomever. The ids are
// the ones the Activity page names a login and a website by (targets in
// web/src/lib/activity-words.ts): an admin's username is not a customer's.
func (c activityAbout) change(e activitylog.Entry) bool {
	if c.signIn(e) {
		return true
	}
	if _, viewed, found := strings.Cut(e.Actor, " as customer:"); found && c.login(viewed, e) {
		return true
	}
	if !strings.HasPrefix(e.Route, "/api/v1/session/admins/") && c.login(e.IDs["username"], e) {
		return true
	}
	// Another website with the same domain was asked for before this one or,
	// when this one was only partly deleted, long after it.
	if asked, found := c.made[e.IDs["domain"]]; found && slices.Contains(websiteCreates, e.Operation) && !e.At.Before(asked) && e.At.Sub(asked) < madeWithin {
		return true
	}
	website := e.IDs["account_id"]
	if website == "" && strings.HasPrefix(e.Route, "/api/v1/accounts/") {
		website = e.IDs["id"]
	}
	_, has := slices.BinarySearch(c.websites, website)
	return has
}

// ---- Recording, for the request gate --------------------------------------

// activityChange is a request the record is about: one that may change
// something (not GET, HEAD or OPTIONS) on the panel API. What an open terminal
// is typed is none, and must not look like one (website_terminal.go).
func activityChange(r *http.Request) bool {
	return !terminalTyping(r) && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions && strings.HasPrefix(r.URL.Path, "/api/")
}

// activityNote is where the gate notes who a change acts for, as soon as
// it knows, so an entry names them even when the change is refused after
// that. No principal noted, no entry: a request without a session or a
// valid token cannot add to the record. The change's handler may add ids
// and a variant to it. mu guards it: the gate, the handler and the
// recorder each reach it.
type activityNoteKey struct{}
type activityNote struct {
	mu        sync.Mutex
	principal operator.Principal
	token     bool
	known     bool
	ids       map[string]string
	variant   string
	event     eventNote // for the event webhooks only (webhook_events.go)
}

// noteActivity notes the principal on a request the record watches; on any
// other request it does nothing.
func noteActivity(r *http.Request, p operator.Principal) {
	if n, _ := r.Context().Value(activityNoteKey{}).(*activityNote); n != nil {
		n.mu.Lock()
		n.principal, n.token, n.known = p, len(r.Header.Values("Authorization")) > 0, true
		n.mu.Unlock()
	}
}

// noteActivityMinter adds to a sign-in link's entry who asked for it: the
// ID of the API token (never the token), else the admin's name.
func noteActivityMinter(ctx context.Context) {
	n, _ := ctx.Value(activityNoteKey{}).(*activityNote)
	if n == nil {
		return
	}
	n.mu.Lock()
	p := n.principal
	n.mu.Unlock()
	if p.TokenID != "" {
		noteActivityID(ctx, "token_id", p.TokenID)
	} else if p.Admin != "" {
		noteActivityID(ctx, "admin", p.Admin)
	}
}

// activityVariants lists, per operation, the variant words a handler may
// note: what the body chose that the sentence needs. Any other word is
// dropped. The Activity page has a sentence for each
// ("operation:variant" in web/src/lib/activity-words.ts).
var activityVariants = map[string][]string{
	"set-website-state":   {"suspended", "active"},
	"set-account-state":   {"suspended", "active"},
	"save-outgoing-email": {"removed"},
	"send-test-alert":     {"not-sent"},
	"send-test-email":     {"not-sent", "unknown"},
	"send-test-webhook":   {"not-sent"},
	"email-setup-link":    {"not-sent", "unknown"},
	"deploy-website-git":  {"stopped"},
	// What of a test copy goes live: all of it, or its files.
	"put-website-copy-live": {"both", "files"},
	"put-website-back":      {"keep"},
	"save-ai-help":          {"on", "off"},
	"save-mcp":              {"on", "off"},
	// Emails to customers about disk space.
	"save-customer-emails": {"on", "off"},
	"save-cron-emails":     {"on", "off"},
	"save-password-links":  {"on", "off"},
	"send-ai-help":         {"not-answered"},
	"save-status-page":     {"on", "off"},
	"write-status-message": {"problem", "maintenance"},
	// The answer to a customer's request, without the note.
	"answer-customer-request":    {"done", "declined"},
	"answer-my-customer-request": {"done", "declined"},
	// The weekly malware scan of every website.
	"change-malware-weekly": {"on", "off"},

	"set-website-git-automatic": {"on", "off"},
	"set-website-git-previews":  {"on", "off"},
	// "stopped" and "raised" are AI help's own (ai_help_auto.go).
	"set-website-ai-help-automatic": {"on", "off", "stopped"},
	"set-website-php-settings":      {"raised"},
	"save-website-terminals":        {"on", "off"},
	// Nobody was signed in yet: WordPress has several administrators.
	"open-website-wordpress":    {"choice"},
	"change-website-protection": {"protect-folder", "add-user", "set-password", "remove-user", "unprotect-folder", "block-address", "unblock-address"},
	"close-website-terminal":    terminalEndWords(),
	// On another server; unknown: its answer was lost.
	"set-server-website-state": {"suspended", "active", "suspended-unknown", "active-unknown"},
	"create-server-website":    {"unknown"},
}

// noteActivityID adds to the change's entry an id its address does not
// hold, such as the account id of the website a create made, or a new
// database's name. It is kept only as activitylog.CleanID keeps a value,
// under a name of 1 to 32 letters, digits or '_'; an id the address holds
// under the same name wins. Outside a recorded change it does nothing.
func noteActivityID(ctx context.Context, name, value string) {
	if name == "domain" {
		// The record keeps no value this long; a domain may be longer.
		noteForEvent(ctx, func(n *eventNote) { n.domain = value })
	}
	n, _ := ctx.Value(activityNoteKey{}).(*activityNote)
	v := activitylog.CleanID(value)
	if n == nil || v == "" || !activitylog.CleanIDName(name) {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ids == nil {
		n.ids = map[string]string{}
	}
	n.ids[name] = v
}

// noteActivityVariant sets the change's variant word. It is kept only when
// activityVariants lists it for the change's operation.
func noteActivityVariant(ctx context.Context, word string) {
	if n, _ := ctx.Value(activityNoteKey{}).(*activityNote); n != nil {
		n.mu.Lock()
		n.variant = word
		n.mu.Unlock()
	}
}

// activityWriter sees the status a handler answers and passes everything
// through unchanged. Unwrap lets http.ResponseController (write deadlines,
// flushing) reach the real writer.
type activityWriter struct {
	http.ResponseWriter
	status int
}

func (a *activityWriter) WriteHeader(code int) {
	if a.status == 0 && code >= 200 {
		a.status = code
	}
	a.ResponseWriter.WriteHeader(code)
}

func (a *activityWriter) Write(b []byte) (int, error) {
	if a.status == 0 {
		a.status = http.StatusOK
	}
	return a.ResponseWriter.Write(b)
}

func (a *activityWriter) Unwrap() http.ResponseWriter { return a.ResponseWriter }

// discardWriter takes an answer nobody sends: the gate asks who a session
// route's change acts for without answering the request (the route's own
// handler answers it).
type discardWriter struct{ header http.Header }

func (d *discardWriter) Header() http.Header {
	if d.header == nil {
		d.header = http.Header{}
	}
	return d.header
}
func (*discardWriter) Write(b []byte) (int, error) { return len(b), nil }
func (*discardWriter) WriteHeader(int)             {}

// sessionActs reports whether a session route's change is made by the
// session it carries. Signing in, a passkey sign-in, a customer's setup from
// its link and a new password from an emailed one make a session; whatever cookie they carry is not who acts.
// Those go to the record of sign-ins, once the operator says who signed in.
func sessionActs(p string) bool {
	switch p {
	case "/api/v1/session/login", "/api/v1/session/passkey-login/begin", "/api/v1/session/passkey-login/finish",
		"/api/v1/session/customer-setup/begin", "/api/v1/session/customer-setup/finish", "/api/v1/session/sign-in-link/finish",
		"/api/v1/session/password-reset/request", "/api/v1/session/password-reset/open", "/api/v1/session/password-reset/finish":
		return false
	}
	return true
}

// activityRecorder turns a finished request into an entry. ops maps
// "METHOD /path" to the operation id Huma registered; it is read once,
// after every route is registered.
type activityRecorder struct {
	store *activitylog.Store
	// events tells the event webhooks of a change, beside its entry.
	events eventSource
	// address keeps where the request came from, for the record of sign-ins.
	address bool
	mux     *routeMux
	api     huma.API
	once    sync.Once
	ops     map[string]string
}

func (rec *activityRecorder) operations() map[string]string {
	rec.once.Do(func() {
		rec.ops = map[string]string{}
		for path, item := range rec.api.OpenAPI().Paths {
			for method, op := range map[string]*huma.Operation{http.MethodPost: item.Post, http.MethodPut: item.Put, http.MethodDelete: item.Delete, http.MethodPatch: item.Patch} {
				if op != nil && op.OperationID != "" {
					rec.ops[method+" "+path] = op.OperationID
				}
			}
		}
	})
	return rec.ops
}

// watch starts watching a change: the request gets a note for the gate to
// fill, the writer is wrapped to see the status, and done (deferred by the
// gate) writes the entry. A handler that panics is recorded as 500 and the
// panic goes on.
func (rec *activityRecorder) watch(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request, func()) {
	note := &activityNote{}
	operation, route := rec.operation(r)
	before := rec.events.before(operation, routeIDs(route, r))
	r = r.WithContext(context.WithValue(r.Context(), activityNoteKey{}, note))
	aw := &activityWriter{ResponseWriter: w}
	return aw, r, func() {
		if v := recover(); v != nil {
			aw.status = http.StatusInternalServerError
			rec.record(r, note, before, aw.status)
			panic(v)
		}
		status := aw.status
		if status == 0 {
			status = http.StatusOK
		}
		rec.record(r, note, before, status)
	}
}

// operation is the request's operation id, or its method and pattern when it
// has none, and the pattern. Both are empty for the catch-all (no route of its
// own) and for a route the mux does not know: there is nothing to name.
func (rec *activityRecorder) operation(r *http.Request) (operation, route string) {
	_, pattern := rec.mux.Handler(r)
	method, route, found := strings.Cut(pattern, " ")
	if !found {
		method, route = r.Method, pattern
	}
	if route == "" || route == "/" {
		return "", ""
	}
	operation = rec.operations()[method+" "+route]
	if operation == "" {
		operation = method + " " + route
	}
	return operation, route
}

func (rec *activityRecorder) record(r *http.Request, note *activityNote, before eventBefore, status int) {
	note.mu.Lock()
	known, principal, token, extra, variant, event := note.known, note.principal, note.token, maps.Clone(note.ids), note.variant, note.event
	note.mu.Unlock()
	if !known {
		return
	}
	operation, route := rec.operation(r)
	if operation == "" {
		return
	}
	ids := routeIDs(route, r)
	for name, value := range extra {
		if _, held := ids[name]; !held {
			ids[name] = value
		}
	}
	if !slices.Contains(activityVariants[operation], variant) {
		variant = ""
	}
	from := ""
	if rec.address {
		from, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	rec.store.Record(activitylog.Entry{Address: from, At: time.Now(), Actor: principal.Actor, Token: token,
		Admin: principal.Admin, AccessKey: principal.AccessKey, TokenID: principal.TokenID, TokenName: principal.TokenName, Operation: operation, Method: r.Method, Route: route, IDs: ids, Variant: variant, Status: status})
	rec.events.after(operation, ids, variant, status, eventBy(principal, principal.Actor), event, before)
}
