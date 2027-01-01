package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/servers"
)

// The Servers page (internal/servers): an admin's other Sifruno servers.
// Here they are looked at and not changed; servers_manage.go changes websites
// there, where an admin saved a token for it. The list holds tokens, so it is an admin's own
// session only: the customer table refuses a restricted session (adminOnly)
// and no token area holds these routes. A token is taken in and never
// answered, noted or logged.

const (
	serversPath         = "/api/v1/servers"
	serverReadingsPath  = "/api/v1/servers/readings"
	serverAskEvery      = time.Minute
	serversUnavailable  = "This panel was started without a place to keep the other servers, so none can be shown or saved. Restart Sifruno; if it keeps happening, check the Sifruno service log."
	serversUnreadable   = "The list of other servers could not be read: the file that keeps it is damaged, so nothing was shown or changed. Move the file named under Technical details out of the way, then add the servers again."
	serversUnwritable   = "The list of other servers could not be saved: the panel could not write the file that keeps it. Nothing was changed. Check that the server has free disk space, then save again."
	serversStale        = "Someone changed the list of servers after this page loaded it, so nothing was changed. Reload to see what is saved now, then make your change again."
	serversMissing      = "That server is not in the list any more, so nothing was changed. Reload the page."
	serversFull         = "The list already holds 20 servers, its limit, so nothing was saved. Remove one first."
	serversNoRevision   = "The save did not say which saved list it replaces, so nothing was saved. Reload the page, then save again."
	serversOnlyForAdmin = "Only an admin of this server can see or change the other servers, so nothing was shown or changed. Sign in as an admin, then try again."
)

func isServersPath(p string) bool { return p == serversPath || strings.HasPrefix(p, serversPath+"/") }

func allowedServersMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && isServersPath(r.URL.Path)
}

// serversFields are each POST's keys for prepareStrictJSON.
func serversFields(p string) []wizardField {
	switch {
	case strings.HasSuffix(p, "/remove"):
		return []wizardField{{name: "expected_revision", whole: true}}
	case serverDismissPath.MatchString(p):
		return nil
	case strings.HasSuffix(p, "/manage"):
		return []wizardField{{name: "token"}, {name: "expected_revision", whole: true}}
	case serverStatePath.MatchString(p):
		return []wizardField{{name: "state"}, {name: "domain"}, {name: "expected_revision", whole: true}, {name: "reason", optional: true}}
	case serverCreatePath.MatchString(p):
		return []wizardField{{name: "domain"}, {name: "title"}, {name: "admin_user"}, {name: "admin_email"}, {name: "admin_password"}, {name: "php_version"}}
	}
	return []wizardField{{name: "name"}, {name: "address"}, {name: "token"}, {name: "expected_revision", whole: true}}
}

// ServerEntry is a saved server, without its token.
type ServerEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name" doc:"What the admin calls it; empty shows the server's own name."`
	Address string `json:"address" doc:"Its panel's address, https://host or https://host:port."`
	Manage  bool   `json:"manage" doc:"A token for managing websites there is saved. The token itself is never answered."`
}

// ServerList is the saved list. Reading it contacts nothing.
type ServerList struct {
	Servers       []ServerEntry `json:"servers"`
	Revision      uint64        `json:"revision" doc:"The list's revision, which a change names as expected_revision."`
	Max           int           `json:"max"`
	ManageProblem string        `json:"manage_problem,omitempty" doc:"The file with the tokens for managing websites, when it cannot be read: no server has manage then."`
}

// ServerReading is one server and what it last answered.
type ServerReading struct {
	ServerEntry
	AskedAt time.Time              `json:"asked_at"`
	Reading *servers.Look          `json:"reading,omitempty"`
	Problem *servers.ServerProblem `json:"problem,omitempty"`
	Changes []ServerChange         `json:"changes,omitempty" doc:"What this panel asked that server for and is not known to be done: it goes on, failed, or nobody knows."`
}

// ServerReadings is this server and each other one.
type ServerReadings struct {
	This          servers.Look    `json:"this"`
	Others        []ServerReading `json:"others"`
	Revision      uint64          `json:"revision"`
	ManageProblem string          `json:"manage_problem,omitempty" doc:"As in the list."`
}

// ServerBody is a server as an admin enters it.
type ServerBody struct {
	Name             string  `json:"name,omitempty"`
	Address          string  `json:"address,omitempty"`
	Token            *string `json:"token,omitempty" doc:"A Look only API token made on that server. Leave out to keep the saved one, which is refused when the address changes."`
	ExpectedRevision *uint64 `json:"expected_revision"`
}

type serverListOutput struct{ Body ServerList }
type serverReadingsOutput struct{ Body ServerReadings }
type addServerInput struct{ Body ServerBody }
type changeServerInput struct {
	ID   string `path:"id"`
	Body ServerBody
}
type removeServerInput struct {
	ID   string `path:"id"`
	Body struct {
		ExpectedRevision *uint64 `json:"expected_revision"`
	}
}

// serverCache keeps each server's last answer, so that everybody together
// asks a server at most once a minute. Only a request for the page fills it:
// nothing is asked in the background, and nothing is kept on disk.
type serverCache struct {
	mu   sync.Mutex
	kept map[string]keptReading
}

type keptReading struct {
	// server is what was asked: a changed address or token is asked again.
	server  servers.Server
	at      time.Time
	reading *servers.Look
	problem *servers.ServerProblem
}

// read answers for each server, asking those whose answer is a minute old, all
// at once. A second request waits for the first one's answers.
func (c *serverCache) read(ctx context.Context, client *servers.Client, list []servers.Server, now func() time.Time) []ServerReading {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := make(map[string]keptReading, len(list))
	var wait sync.WaitGroup
	var mu sync.Mutex
	for _, server := range list {
		kept, found := c.kept[server.ID]
		if found && kept.server.Address == server.Address && kept.server.Token == server.Token && now().Sub(kept.at) < serverAskEvery {
			mu.Lock() // those asked before this one may be answering
			next[server.ID] = kept
			mu.Unlock()
			continue
		}
		wait.Go(func() {
			// A page that is closed meanwhile must not leave "no answer"
			// behind for the next one.
			reading, problem := client.Ask(context.WithoutCancel(ctx), server.Address, server.Token)
			mu.Lock()
			next[server.ID] = keptReading{server: server, at: now(), reading: reading, problem: problem}
			mu.Unlock()
		})
	}
	wait.Wait()
	c.kept = next
	out := make([]ServerReading, len(list))
	for i, server := range list {
		kept := next[server.ID]
		out[i] = ServerReading{ServerEntry: ServerEntry{ID: server.ID, Name: server.Name, Address: server.Address}, AskedAt: kept.at.UTC(), Reading: kept.reading, Problem: kept.problem}
	}
	return out
}

// forget has the next request for the page ask this server again: a website
// there was changed from here.
func (c *serverCache) forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.kept, id)
}

// serversAdmin refuses anyone but an admin's own session (the second lock: the
// customer table and the token check already did) and a panel without the
// store.
func serversAdmin(ctx context.Context, o Options) error {
	if o.Servers == nil {
		return huma.Error503ServiceUnavailable(serversUnavailable)
	}
	p, admitted := requestPrincipal(ctx)
	if !admitted || p.Restricted() || p.TokenID != "" {
		return huma.Error403Forbidden(serversOnlyForAdmin)
	}
	return nil
}

func serversError(o Options, err error) error {
	var field *servers.FieldError
	var token *refusedToken
	switch {
	case errors.As(err, &token):
		out := &siteProblem{ErrorModel: huma.ErrorModel{Title: http.StatusText(http.StatusUnprocessableEntity), Status: http.StatusUnprocessableEntity,
			Detail: token.What + ", so the token was not saved. " + token.Why + " " + token.Next}, Code: "token_not_taken"}
		out.Errors = []*huma.ErrorDetail{{Location: "body.token", Message: "other server: " + token.Technical}}
		return out
	case errors.Is(err, servers.ErrManageUnreadable):
		return huma.Error503ServiceUnavailable(manageUnreadable, errors.New(o.Servers.ManagePath()))
	case errors.Is(err, servers.ErrNoManage):
		return huma.Error409Conflict(manageNone)
	case errors.Is(err, servers.ErrTokenDropped):
		return huma.Error503ServiceUnavailable(manageTokenGone)
	case errors.Is(err, errManageUnwritable):
		return huma.Error503ServiceUnavailable(manageUnwritable)
	case errors.As(err, &field):
		labels := map[string]string{"name": "The name", "address": "The address", "token": "The token"}
		return huma.Error422UnprocessableEntity(labels[field.Field]+" "+field.Reason+" Nothing was saved.", &huma.ErrorDetail{Location: "body." + field.Field, Message: "servers: " + field.Field + " failed the check"})
	case errors.Is(err, servers.ErrStale):
		return huma.Error409Conflict(serversStale)
	case errors.Is(err, servers.ErrMissing):
		return huma.Error404NotFound(serversMissing)
	case errors.Is(err, servers.ErrFull):
		return huma.Error409Conflict(serversFull)
	case errors.Is(err, servers.ErrUnreadable):
		return huma.Error503ServiceUnavailable(serversUnreadable, errors.New(o.Servers.Path()))
	}
	return huma.Error503ServiceUnavailable(serversUnwritable)
}

func registerServers(a huma.API, o Options) {
	cache, work := &serverCache{}, &serverWork{}
	client := o.ServersClient
	if client == nil {
		client = &servers.Client{}
	}
	// Which servers may be changed. A damaged file of those tokens leaves the
	// list readable.
	manages := func() (map[string]bool, string) {
		ids, err := o.Servers.ManagedIDs()
		if errors.Is(err, servers.ErrManageUnreadable) {
			return nil, o.Servers.ManagePath()
		}
		return ids, ""
	}
	view := func(saved servers.Saved) *serverListOutput {
		ids, problem := manages()
		out := ServerList{Servers: []ServerEntry{}, Revision: saved.Revision, Max: servers.MaxServers, ManageProblem: problem}
		for _, v := range saved.Views() {
			out.Servers = append(out.Servers, ServerEntry{ID: v.ID, Name: v.Name, Address: v.Address, Manage: ids[v.ID]})
		}
		return &serverListOutput{Body: out}
	}
	saved := func(ctx context.Context) (servers.Saved, error) {
		if err := serversAdmin(ctx, o); err != nil {
			return servers.Saved{}, err
		}
		list, err := o.Servers.Read()
		if err != nil {
			return list, serversError(o, err)
		}
		return list, nil
	}
	changed := func(ctx context.Context, revision *uint64, change func(uint64) (servers.Saved, error)) (*serverListOutput, error) {
		if err := serversAdmin(ctx, o); err != nil {
			return nil, err
		}
		if revision == nil {
			return nil, huma.Error422UnprocessableEntity(serversNoRevision)
		}
		list, err := change(*revision)
		if err != nil {
			return nil, serversError(o, err)
		}
		return view(list), nil
	}
	const who = "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). "

	huma.Register(a, huma.Operation{OperationID: "list-servers", Method: http.MethodGet, Path: serversPath, SkipValidateParams: true,
		Summary:     "The other servers that are saved",
		Description: who + "Contacts no server. A token is never answered."},
		func(ctx context.Context, _ *struct{}) (*serverListOutput, error) {
			list, err := saved(ctx)
			if err != nil {
				return nil, err
			}
			return view(list), nil
		})

	huma.Register(a, huma.Operation{OperationID: "read-servers", Method: http.MethodGet, Path: serverReadingsPath, SkipValidateParams: true,
		Summary:     "This server and each other one, as they answer",
		Description: who + "Asks each saved server for GET /api/v1/look with its token, all at once, waiting at most 5 seconds; an answer is reused for a minute. A server that does not answer as it should has a problem instead of a reading."},
		func(ctx context.Context, _ *struct{}) (*serverReadingsOutput, error) {
			list, err := saved(ctx)
			if err != nil {
				return nil, err
			}
			// This server is read beside the others, not after them.
			this := make(chan servers.Look, 1)
			go func() { this <- lookOf(ctx, o) }()
			others := cache.read(ctx, client, list.Servers, time.Now)
			ids, problem := manages()
			for i := range others {
				others[i].Manage, others[i].Changes = ids[others[i].ID], work.changes(others[i].ID)
			}
			return &serverReadingsOutput{Body: ServerReadings{This: <-this, Others: others, Revision: list.Revision, ManageProblem: problem}}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "add-server", Method: http.MethodPost, Path: serversPath, MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Add another server to the Servers page",
		Description: who + "With Origin and the CSRF header. Takes name, address, token and expected_revision. Nothing is sent to that server until the page is read."},
		func(ctx context.Context, in *addServerInput) (*serverListOutput, error) {
			return changed(ctx, in.Body.ExpectedRevision, func(revision uint64) (servers.Saved, error) {
				return o.Servers.Add(servers.Change{Name: in.Body.Name, Address: in.Body.Address, Token: in.Body.Token}, revision)
			})
		})

	huma.Register(a, huma.Operation{OperationID: "change-server", Method: http.MethodPost, Path: serversPath + "/{id}", MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Change a saved server's name, address or token",
		Description: who + "With Origin and the CSRF header. Takes name, address, token and expected_revision; token may be left out only while the address stays as it is. Changes nothing on that server."},
		func(ctx context.Context, in *changeServerInput) (*serverListOutput, error) {
			return changed(ctx, in.Body.ExpectedRevision, func(revision uint64) (servers.Saved, error) {
				before := addressOf(o, in.ID)
				list, err := o.Servers.Change(in.ID, servers.Change{Name: in.Body.Name, Address: in.Body.Address, Token: in.Body.Token}, revision)
				if err == nil && addressOf(o, in.ID) != before {
					work.forgetAll(in.ID)
				}
				return list, err
			})
		})

	huma.Register(a, huma.Operation{OperationID: "remove-server", Method: http.MethodPost, Path: serversPath + "/{id}/remove", MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Forget a saved server and its tokens",
		Description: who + "With Origin and the CSRF header. Takes expected_revision. The tokens still exist on that server until they are revoked there."},
		func(ctx context.Context, in *removeServerInput) (*serverListOutput, error) {
			return changed(ctx, in.Body.ExpectedRevision, func(revision uint64) (servers.Saved, error) {
				list, err := o.Servers.Remove(in.ID, revision)
				if err == nil {
					work.forgetAll(in.ID)
				}
				return list, err
			})
		})

	registerServersManage(a, o, client, cache, work, changed)
	registerDismissServerChange(a, o, work)
}

// addressOf is a saved server's address, or "".
func addressOf(o Options, id string) string {
	saved, _ := o.Servers.Read()
	for _, v := range saved.Views() {
		if v.ID == id {
			return v.Address
		}
	}
	return ""
}
