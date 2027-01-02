package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/siteterminal"
	"sifruno/internal/termwire"
)

// A terminal in the browser: a shell as a website's own user, for an admin.
// The shell is the root broker's (internal/hostaccounts/terminal.go), who may
// have one open and until when is internal/siteterminal's. What is here are
// the routes, and they add no way around the panel's own rules: each request,
// a key pressed too, passes the session, origin, CSRF and admin checks every
// other route has. That is why the page types with POST requests and reads one
// long GET, and there is no WebSocket, which has none of these.
//
// An API token uses none of these routes (tokenRefusedTerminal), a customer
// and an admin viewing as one neither (customer_routes.go). Activity has who
// opened one and how it ended. The requests that type are not in it, and no
// refusal here repeats any of their body.

const (
	terminalSettingPath = "/api/v1/websites/terminals"
	terminalBase        = "/api/v1/websites/sites/{account_id}/terminals"
	// terminalWrite is how long one piece of the stream may take to reach the
	// browser. A browser that took nothing for so long is gone.
	terminalWrite = 2 * time.Minute
	// terminalBody is the most an input's body holds: siteterminal.MaxTyped
	// in base64, and the rest.
	terminalBody = 32 << 10
)

// TerminalSetting is the switch in Settings.
type TerminalSetting struct {
	On       bool   `json:"on" doc:"Whether an admin may open a terminal on a website. Off until an admin turns it on."`
	Open     int    `json:"open" doc:"How many are open now. Turning them off ends all of them."`
	Revision uint64 `json:"revision" doc:"The saved setting's revision, which a save names as expected_revision; 0 when never saved."`
}

// TerminalSettingBody turns terminals on or off.
type TerminalSettingBody struct {
	On               bool    `json:"on"`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a save over a newer one is refused (409)."`
}

// TerminalSize is the size of the terminal on the page.
type TerminalSize struct {
	Columns int `json:"columns" doc:"2 to 1000."`
	Rows    int `json:"rows" doc:"1 to 500."`
}

// TerminalOpened is a terminal that is open.
type TerminalOpened struct {
	ID string `json:"id" doc:"Names the terminal in its other routes, for the session that opened it and no other."`
}

// TerminalInputBody is what the page types.
type TerminalInputBody struct {
	Sequence uint64 `json:"sequence" doc:"1 for the terminal's first input, and one more for each after it. The same number again is typed once."`
	Data     string `json:"data" doc:"What was typed or pasted, in base64, at most 16 KiB of it."`
	Pressed  bool   `json:"pressed" doc:"Whether a person typed or pasted any of data. What the page answers a program by itself does not keep the terminal open."`
	Resume   bool   `json:"resume" doc:"True once after the output said that a program did not take what was typed: nothing typed before that follows, so data is typed again."`
	Columns  int    `json:"columns" doc:"The new width when the size changed, else 0; rows the same."`
	Rows     int    `json:"rows"`
}

type terminalSettingOutput struct{ Body TerminalSetting }
type terminalSettingInput struct{ Body TerminalSettingBody }
type terminalOpenInput struct {
	AccountID string `path:"account_id"`
	Body      TerminalSize
}
type terminalOpenOutput struct{ Body TerminalOpened }
type terminalTypeInput struct {
	AccountID  string `path:"account_id"`
	TerminalID string `path:"terminal_id"`
	Body       TerminalInputBody
}
type terminalCloseInput struct {
	AccountID  string `path:"account_id"`
	TerminalID string `path:"terminal_id"`
	Body       struct{}
}

const (
	terminalNotSetUp   = "Terminals are not set up on this server: this panel runs without the Panel helper, so nothing was opened or changed. Check the Sifruno service log."
	terminalAdminOnly  = "Only an admin's own sign-in can use a terminal, so nothing was done. Sign in to the panel as an admin, then try again."
	terminalOff        = "Terminals are turned off on this server, so none was opened. Turn them on in Settings, then try again."
	terminalSuspended  = "This website is suspended, so nothing runs as its user and no terminal was opened. Resume the website, then try again."
	terminalBusy       = "This website cannot have a terminal right now, so none was opened: it is suspended or has no web server set up, or a change to it, such as a restore, is still running. Try again when that is done."
	terminalLimit      = "Too many terminals are open, so this one was not opened: at most 2 for one website and 6 for the whole server. End one of them, then try again."
	terminalMany       = "You have 4 terminals open in this sign-in, so this one was not opened: the browser needs its other connections for the rest of the panel. End one of them, then try again."
	terminalNoAnswer   = "The Panel helper did not open a terminal. Try again; if it stays like this, check the Panel helper on the server (journalctl -u sifruno-broker)."
	terminalEndedEarly = "The terminal was ended while it was being opened: terminals were turned off, or the panel is restarting. Reload the page, then try again."
	terminalGone       = "This terminal is not open any more, or another sign-in opened it. Open a new one."
	terminalShown      = "This terminal is already shown on another page. Open a new one here."
	terminalOrder      = "What was typed arrived out of order, so it was not typed. Open a new terminal."
	terminalBadInput   = "The terminal did not understand this input, so it was not typed. Open a new terminal."
	terminalBadSize    = "The terminal's size must be 2 to 1000 columns and 1 to 500 rows, so none was opened. Reload the page, then try again."
	terminalStopping   = "The panel is restarting, so no terminal was opened. Wait a moment, then try again."

	terminalStale      = "Someone changed this setting after the page loaded it, so nothing was changed. Reload to see it as it is now, then make your change again."
	terminalUnwritable = "The setting could not be saved: the panel could not write the file that keeps it. Nothing was changed. Check that the server has free disk space, then save again."
	terminalNoRevision = "The save did not say which saved setting it replaces, so nothing was saved. Reload the page, then save again."
)

// terminalPath is any route of one website's terminals.
var terminalPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/terminals(?:/[a-f0-9]{32}/(input|close))?$`)

var terminalFields = map[string][]wizardField{
	"setting": {{name: "on", flag: true}, {name: "expected_revision", whole: true}},
	"open":    {{name: "columns", whole: true}, {name: "rows", whole: true}},
	"input":   {{name: "sequence", whole: true}, {name: "data"}, {name: "pressed", flag: true}, {name: "resume", flag: true}, {name: "columns", whole: true}, {name: "rows", whole: true}},
	"close":   {},
}

// terminalRoute names a terminal POST: "setting", "open", "input", "close",
// or "".
func terminalRoute(r *http.Request) string {
	if r.Method != http.MethodPost {
		return ""
	}
	if r.URL.Path == terminalSettingPath {
		return "setting"
	}
	switch m := terminalPath.FindStringSubmatch(r.URL.Path); {
	case m == nil:
		return ""
	case m[1] == "":
		return "open"
	default:
		return m[1]
	}
}

func allowedTerminalMutation(r *http.Request) bool { return terminalRoute(r) != "" }

func prepareTerminalJSON(w http.ResponseWriter, r *http.Request) bool {
	route := terminalRoute(r)
	return prepareStrictJSONWithin(w, r, terminalFields[route], terminalBody)
}

// terminalTyping is true for the requests of an open terminal that Activity
// does not have: a key pressed is no change to record, and the end is recorded
// by whatever ended it (RecordTerminalEnd).
func terminalTyping(r *http.Request) bool {
	route := terminalRoute(r)
	return route == "input" || route == "close"
}

// tokenRefusedTerminal is true on every route of terminals.
func tokenRefusedTerminal(p string) bool {
	if p == terminalSettingPath {
		return true
	}
	rest, ok := strings.CutPrefix(p, "/api/v1/websites/sites/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	return len(parts) >= 2 && parts[1] == "terminals"
}

// terminalAdmin is the session that asks: an admin's own. The gate has refused
// everyone else before; this is the second lock.
func terminalAdmin(ctx context.Context) (operator.Principal, error) {
	p, admitted := requestPrincipal(ctx)
	if !admitted || p.Restricted() || p.TokenID != "" || p.Session == "" {
		return p, huma.Error403Forbidden(terminalAdminOnly)
	}
	return p, nil
}

// terminalEndWord is a reason as Activity keeps it: its words have no '_'.
func terminalEndWord(reason string) string { return strings.ReplaceAll(reason, "_", "-") }

func terminalEndWords() []string {
	var words []string
	for _, reason := range siteterminal.Reasons {
		words = append(words, terminalEndWord(reason))
	}
	return words
}

// RecordTerminalEnd writes to the record of changes how a terminal ended, for
// the one who opened it.
func RecordTerminalEnd(store *activitylog.Store) func(siteterminal.Opened, string) {
	return func(o siteterminal.Opened, reason string) {
		store.Record(activitylog.Entry{At: time.Now(), Actor: o.By.Actor, Admin: o.By.Admin, AccessKey: o.By.AccessKey, Operation: "close-website-terminal", Method: http.MethodPost, Route: terminalBase + "/{terminal_id}/close",
			IDs: map[string]string{"account_id": o.AccountID, "domain": o.Domain}, Variant: terminalEndWord(reason), Status: http.StatusOK})
	}
}

func terminalInput(b TerminalInputBody) (siteterminal.Input, error) {
	data, err := base64.StdEncoding.DecodeString(b.Data)
	return siteterminal.Input{Sequence: b.Sequence, Data: data, Pressed: b.Pressed, Resume: b.Resume, Columns: b.Columns, Rows: b.Rows}, err
}

func registerWebsiteTerminals(mux *routeMux, a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-website-terminals", Method: http.MethodGet, Path: terminalSettingPath, SkipValidateParams: true,
		Summary:     "Whether admins may open a terminal on a website",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403)."},
		func(ctx context.Context, _ *struct{}) (*terminalSettingOutput, error) {
			if _, err := terminalAdmin(ctx); err != nil {
				return nil, err
			}
			if o.Terminals == nil {
				return nil, huma.Error503ServiceUnavailable(terminalNotSetUp)
			}
			return terminalSettingAnswer(o)
		})
	huma.Register(a, huma.Operation{OperationID: "save-website-terminals", Method: http.MethodPost, Path: terminalSettingPath, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Turn terminals on websites on or off",
		Description: "An admin's own session only, with Origin and the CSRF header (a customer's, or an admin's viewing as a customer: 403; an API token: 403). Off ends every terminal that is open."},
		func(ctx context.Context, in *terminalSettingInput) (*terminalSettingOutput, error) {
			if _, err := terminalAdmin(ctx); err != nil {
				return nil, err
			}
			if o.Terminals == nil {
				return nil, huma.Error503ServiceUnavailable(terminalNotSetUp)
			}
			if in.Body.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity(terminalNoRevision)
			}
			if in.Body.On {
				noteActivityVariant(ctx, "on")
			} else {
				noteActivityVariant(ctx, "off")
			}
			_, err := o.Terminals.Save(in.Body.On, *in.Body.ExpectedRevision)
			switch {
			case errors.Is(err, siteterminal.ErrStale):
				return nil, huma.Error409Conflict(terminalStale)
			case errors.Is(err, siteterminal.ErrUnreadable):
				return nil, terminalUnreadable(o, err)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(terminalUnwritable, errors.New("terminal setting: "+err.Error()))
			}
			return terminalSettingAnswer(o)
		})
	huma.Register(a, huma.Operation{OperationID: "open-website-terminal", Method: http.MethodPost, Path: terminalBase, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Open a terminal as a website's own user",
		Description: "An admin's own session only, with Origin and the CSRF header (a customer's, or an admin's viewing as a customer: 403; an API token: 403). Starts bash as the website's Linux user in its public_html, inside its limits. The page must read the terminal's output within 10 seconds; the terminal ends with that stream. At most 2 are open for a website, 6 on the server and 4 in one sign-in."},
		func(ctx context.Context, in *terminalOpenInput) (*terminalOpenOutput, error) {
			p, err := terminalAdmin(ctx)
			if err != nil {
				return nil, err
			}
			site, account, err := findWebsite(ctx, o, in.AccountID)
			if err != nil {
				return nil, err
			}
			switch {
			case o.Terminals == nil:
				return nil, huma.Error503ServiceUnavailable(terminalNotSetUp)
			case site.State == partlyDeleted:
				return nil, huma.Error409Conflict(websitePartly)
			case account.State == "recovery_required":
				return nil, huma.Error503ServiceUnavailable(filesNeedsCheck, websiteRecoveryNote)
			case account.State == "suspended":
				return nil, huma.Error409Conflict(terminalSuspended)
			case !termwire.ValidSize(in.Body.Columns, in.Body.Rows):
				return nil, huma.Error422UnprocessableEntity(terminalBadSize)
			}
			id, err := o.Terminals.Open(ctx, siteterminal.Opened{AccountID: account.ID, Domain: site.Domain, By: p}, hostaccounts.TerminalInput{Columns: in.Body.Columns, Rows: in.Body.Rows})
			if err != nil {
				return nil, terminalOpenError(o, err)
			}
			return &terminalOpenOutput{Body: TerminalOpened{ID: id}}, nil
		})
	huma.Register(a, huma.Operation{OperationID: "type-in-website-terminal", Method: http.MethodPost, Path: terminalBase + "/{terminal_id}/input", DefaultStatus: http.StatusNoContent, MaxBodyBytes: terminalBody, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Type in a terminal",
		Description: "The session that opened the terminal only, with Origin and the CSRF header. One input at a time, numbered from 1. When a program takes nothing for 5 seconds, the rest of the input and what the program had not read are thrown away, the output says so, and nothing more is typed until an input with resume. Nothing of it is kept or logged."},
		func(ctx context.Context, in *terminalTypeInput) (*struct{}, error) {
			p, err := terminalAdmin(ctx)
			if err != nil {
				return nil, err
			}
			if o.Terminals == nil {
				return nil, huma.Error503ServiceUnavailable(terminalNotSetUp)
			}
			input, err := terminalInput(in.Body)
			if err != nil {
				return nil, huma.Error422UnprocessableEntity(terminalBadInput)
			}
			return nil, terminalError(o.Terminals.Type(siteterminal.Ref{ID: in.TerminalID, AccountID: in.AccountID, Session: p.Session}, input))
		})
	huma.Register(a, huma.Operation{OperationID: "close-website-terminal", Method: http.MethodPost, Path: terminalBase + "/{terminal_id}/close", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "End a terminal",
		Description: "The session that opened the terminal only, with Origin and the CSRF header. Everything that runs in the terminal ends."},
		func(ctx context.Context, in *terminalCloseInput) (*struct{}, error) {
			p, err := terminalAdmin(ctx)
			if err != nil {
				return nil, err
			}
			if o.Terminals == nil {
				return nil, huma.Error503ServiceUnavailable(terminalNotSetUp)
			}
			return nil, terminalError(o.Terminals.Close(siteterminal.Ref{ID: in.TerminalID, AccountID: in.AccountID, Session: p.Session}))
		})

	mux.HandleFunc("GET "+terminalBase+"/{terminal_id}/output", func(w http.ResponseWriter, r *http.Request) {
		p, err := terminalAdmin(r.Context())
		if err == nil && o.Terminals == nil {
			err = huma.Error503ServiceUnavailable(terminalNotSetUp)
		}
		if err != nil {
			writeFileProblem(w, err)
			return
		}
		// The listener gives a request seconds to arrive and to be answered.
		// The read limit must go: when it ends, net/http takes the browser for
		// gone. The write limit moves on with every piece.
		control := http.NewResponseController(w)
		_ = control.SetReadDeadline(time.Time{})
		begun := false
		err = o.Terminals.Stream(r.Context(), siteterminal.Ref{ID: r.PathValue("terminal_id"), AccountID: r.PathValue("account_id"), Session: p.Session}, func(frame []byte) error {
			if !begun {
				begun = true
				w.Header().Set("Content-Type", "application/octet-stream")
				w.WriteHeader(http.StatusOK)
			}
			_ = control.SetWriteDeadline(time.Now().Add(terminalWrite))
			if _, err := w.Write(frame); err != nil {
				return err
			}
			return control.Flush()
		})
		if err != nil {
			writeFileProblem(w, terminalError(err))
		}
	})
	documentTerminalOutput(a)
}

func terminalSettingAnswer(o Options) (*terminalSettingOutput, error) {
	saved, open, err := o.Terminals.Setting()
	if err != nil {
		return nil, terminalUnreadable(o, err)
	}
	return &terminalSettingOutput{Body: TerminalSetting{On: saved.On, Open: open, Revision: saved.Revision}}, nil
}

// terminalUnreadable is the answer when the setting's file is damaged.
func terminalUnreadable(o Options, err error) error {
	return huma.Error503ServiceUnavailable("The setting for terminals could not be read: the file that keeps it is damaged, so no terminal opens. Nothing was changed. Move the file named under Technical details out of the way, then turn terminals on or off again.", errors.New(o.Terminals.Path()+": "+err.Error()))
}

// terminalOpenError explains why a terminal did not open.
func terminalOpenError(o Options, err error) error {
	technical := errors.New("account service: " + err.Error())
	var early *siteterminal.EndedEarly
	switch {
	case errors.Is(err, siteterminal.ErrOff):
		return huma.Error409Conflict(terminalOff)
	case errors.Is(err, siteterminal.ErrMany):
		return huma.Error409Conflict(terminalMany)
	case errors.Is(err, siteterminal.ErrStopping):
		return huma.Error503ServiceUnavailable(terminalStopping)
	case errors.Is(err, siteterminal.ErrUnreadable):
		return terminalUnreadable(o, err)
	case errors.As(err, &early):
		return huma.Error409Conflict(terminalEndedEarly)
	case errors.Is(err, hostaccounts.ErrTerminalLimit):
		return huma.Error409Conflict(terminalLimit, technical)
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(terminalBusy, technical)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(websiteNotFound)
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(filesNeedsCheck, technical)
	}
	return huma.Error503ServiceUnavailable(terminalNoAnswer, technical)
}

// terminalError explains a refusal of an open terminal's routes.
func terminalError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, siteterminal.ErrShown):
		return huma.Error409Conflict(terminalShown)
	case errors.Is(err, siteterminal.ErrOrder):
		return huma.Error409Conflict(terminalOrder)
	case errors.Is(err, siteterminal.ErrInput):
		return huma.Error422UnprocessableEntity(terminalBadInput)
	}
	return huma.Error404NotFound(terminalGone)
}

// documentTerminalOutput describes the stream in the API description, as the
// Huma routes are.
func documentTerminalOutput(a huma.API) {
	id := func(name string) *huma.Param {
		return &huma.Param{Name: name, In: "path", Required: true, Schema: &huma.Schema{Type: "string", Pattern: websiteAccountForm}}
	}
	problem := map[string]*huma.MediaType{"application/problem+json": {Schema: &huma.Schema{Type: "object"}}}
	op := &huma.Operation{OperationID: "read-website-terminal", Method: http.MethodGet, Path: terminalBase + "/{terminal_id}/output", Summary: "Read what a terminal shows",
		Description: "The session that opened the terminal only, once: the terminal ends with this stream. It is a row of frames: one byte for the kind, two for the length (big endian), then the content. Kind 3 is what the terminal shows, 5 the seconds left until it ends because no key was pressed (two bytes; 0 takes that back), 0 says only that the stream is there, and 4 is the last: the shell's exit status in two bytes (65535: none), then the reason in lower-case letters.",
		Parameters:  []*huma.Param{id("account_id"), id("terminal_id")}, Responses: map[string]*huma.Response{}}
	for _, code := range []string{"403", "404", "409", "503"} {
		op.Responses[code] = &huma.Response{Description: "A problem: what happened, why and what to do.", Content: problem}
	}
	op.Responses["200"] = &huma.Response{Description: "The frames.", Content: map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}
	a.OpenAPI().AddOperation(op)
}
