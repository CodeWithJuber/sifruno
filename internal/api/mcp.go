package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/mcp"
	"sifruno/internal/version"
)

// /mcp is where an AI assistant connects to the panel with an API token, to
// ask about the server's websites (internal/mcp has the protocol, mcp_tools.go
// what it can ask). It only reads.
//
// It is off until an admin turns it on, and then an address the panel does not
// know: every request falls through to what answers those. While it is on, each
// question becomes a GET of the panel's own API, made here with the
// assistant's token and answered by the same handler, from its first check on.
// So a token reads nothing here that it could not read there, and a route that
// changes who may use it changes it here too.

const (
	mcpPath        = "/mcp"
	mcpSettingPath = "/api/v1/mcp"

	// mcpCallWait bounds a question; the answer then has the rest of
	// mcpAnswerWait to leave.
	mcpCallWait   = 45 * time.Second
	mcpAnswerWait = 60 * time.Second
	// mcpListWait bounds the storage's list of backups, so that how the last
	// backup ended is still told when the storage is slow.
	mcpListWait = 30 * time.Second
)

var mcpSettingFields = []wizardField{{name: "on", flag: true}, {name: "expected_revision", whole: true}}

func isMCPSettingPath(p string) bool { return p == mcpSettingPath }

func allowedMCPSettingMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && isMCPSettingPath(r.URL.Path)
}

// MCPSetting is whether AI assistants may connect.
type MCPSetting struct {
	On       bool   `json:"on" doc:"Whether an AI assistant may connect at /mcp with an API token. Off until an admin turns it on; while it is off, nothing answers there."`
	Revision uint64 `json:"revision" doc:"The saved setting's revision, which a save names as expected_revision; 0 when never saved."`
}

// MCPSettingBody turns it on or off.
type MCPSettingBody struct {
	On               bool    `json:"on"`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a save over a newer one is refused (409)."`
}

type mcpSettingOutput struct{ Body MCPSetting }
type mcpSettingInput struct{ Body MCPSettingBody }

const (
	mcpAdminOnly  = "Only an admin's own sign-in can use this setting, so nothing was done. Sign in to the panel as an admin, then try again."
	mcpNotSetUp   = "This panel runs without the folder that keeps this setting, so AI assistants cannot connect and nothing was changed. Check the Sifruno service log."
	mcpStale      = "Someone changed this setting after the page loaded it, so nothing was changed. Reload to see it as it is now, then make your change again."
	mcpUnwritable = "The setting could not be saved: the panel could not write the file that keeps it. Nothing was changed. Check that the server has free disk space, then save again."
	mcpNoRevision = "The save did not say which saved setting it replaces, so nothing was saved. Reload the page, then save again."
	mcpUnreadable = "The saved setting could not be read, so AI assistants cannot connect and nothing was changed. Move the file named under Technical details out of the way on the server, then reload this page and turn it on again."
)

func registerMCPSetting(a huma.API, o Options) {
	// answer is the setting now, for an admin's own session.
	answer := func() (*mcpSettingOutput, error) {
		v, err := o.Assistants.Read()
		if err != nil {
			return nil, huma.Error503ServiceUnavailable(mcpUnreadable, errors.New(o.Assistants.Path()+": "+err.Error()))
		}
		return &mcpSettingOutput{Body: MCPSetting{On: v.On, Revision: v.Revision}}, nil
	}
	admitted := func(ctx context.Context) error {
		p, ok := requestPrincipal(ctx)
		switch {
		case !ok || p.Restricted() || p.TokenID != "" || p.Session == "":
			return huma.Error403Forbidden(mcpAdminOnly)
		case o.Assistants == nil:
			return huma.Error503ServiceUnavailable(mcpNotSetUp)
		}
		return nil
	}
	huma.Register(a, huma.Operation{OperationID: "get-mcp", Method: http.MethodGet, Path: mcpSettingPath, SkipValidateParams: true,
		Summary:     "Whether AI assistants may connect",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403)."},
		func(ctx context.Context, _ *struct{}) (*mcpSettingOutput, error) {
			if err := admitted(ctx); err != nil {
				return nil, err
			}
			return answer()
		})
	huma.Register(a, huma.Operation{OperationID: "save-mcp", Method: http.MethodPost, Path: mcpSettingPath, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Let AI assistants connect, or stop them",
		Description: "An admin's own session only, with Origin and the CSRF header (a customer's, or an admin's viewing as a customer: 403; an API token: 403). On opens /mcp to API tokens, for reading; off closes it at once."},
		func(ctx context.Context, in *mcpSettingInput) (*mcpSettingOutput, error) {
			if err := admitted(ctx); err != nil {
				return nil, err
			}
			if in.Body.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity(mcpNoRevision)
			}
			if in.Body.On {
				noteActivityVariant(ctx, "on")
			} else {
				noteActivityVariant(ctx, "off")
			}
			_, err := o.Assistants.Save(in.Body.On, *in.Body.ExpectedRevision)
			switch {
			case errors.Is(err, mcp.ErrStale):
				return nil, huma.Error409Conflict(mcpStale)
			case err != nil && !errors.Is(err, mcp.ErrUnreadable):
				return nil, huma.Error503ServiceUnavailable(mcpUnwritable, errors.New("AI assistants setting: "+err.Error()))
			}
			return answer()
		})
}

// assistantsAt reports whether the request is for /mcp while it is on.
func assistantsAt(r *http.Request, o Options) bool {
	return r.URL.Path == mcpPath && o.Operator != nil && o.Assistants != nil && o.Assistants.On()
}

// serveMCP answers a request at /mcp. The gate has checked its host and its
// origin; panel is the whole panel, gate included.
func serveMCP(w http.ResponseWriter, r *http.Request, o Options, limits *mcp.Limits, panel http.Handler) {
	if r.Method != http.MethodPost {
		mcp.MethodNotAllowed(w)
		return
	}
	// A browser's session is no way in: an assistant has a token of its own,
	// which an admin can see, and revoke by itself.
	if len(r.Header.Values("Authorization")) == 0 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		mcp.Fail(w, http.StatusUnauthorized, "Connect with an API token of this panel, in the header Authorization: Bearer <token>. An admin makes one under Security, API tokens.")
		return
	}
	p, ok := o.Operator.AuthorizePrincipal(w, r, true)
	if !ok {
		return
	}
	if retry, ok := limits.Allow(p.TokenID); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		mcp.Fail(w, http.StatusTooManyRequests, "This API token asked too much in a short time. Wait a few seconds, then go on.")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(mcpAnswerWait))
	ctx, cancel := context.WithTimeout(r.Context(), mcpCallWait)
	defer cancel()
	server := mcp.Server{Name: "sifruno", Title: "Sifruno", Version: version.Current().Version, Instructions: mcpInstructions}
	server.Serve(w, r.WithContext(ctx), mcpTools(p, limits, mcpReader{panel: panel, from: r}))
}
