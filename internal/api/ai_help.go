package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/aihelp"
)

// AI help (internal/aihelp): a model the admin chooses explains a website's
// error log. These are its settings; ai_help_explain.go asks when an admin
// presses a button, and ai_help_auto.go by itself on the websites an admin
// chose. Off until an admin turns it on, and off means no connection is made. The settings hold a
// key, so they are an admin's own session only, as outgoing email is: the
// customer table refuses a restricted session (adminOnly) and no token area
// holds these routes. The key is taken in and never answered, noted or
// logged.

const (
	aiHelpPath       = "/api/v1/ai-help"
	aiHelpModelsPath = "/api/v1/ai-help/models"
)

func isAIHelpPath(p string) bool { return p == aiHelpPath || strings.HasPrefix(p, aiHelpPath+"/") }

func allowedAIHelpMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && isAIHelpPath(r.URL.Path)
}

// aiHelpFields are each POST's keys for prepareStrictJSON.
func aiHelpFields(p string) []wizardField {
	switch {
	case p == aiHelpPath:
		return []wizardField{{name: "kind"}, {name: "address"}, {name: "key"}, {name: "model"}, {name: "off", flag: true}, {name: "expected_revision", whole: true}}
	case p == aiHelpModelsPath:
		return []wizardField{{name: "kind"}, {name: "address"}, {name: "key"}}
	case strings.HasSuffix(p, "/send"):
		return []wizardField{{name: "id"}}
	case strings.HasSuffix(p, "/automatic"):
		return aiAutoFields()
	}
	return nil
}

// AIHelp is what is saved, without the key.
type AIHelp struct {
	On        bool            `json:"on"`
	Kind      string          `json:"kind" doc:"claude, or other: a service that speaks the OpenAI chat format. Empty while off."`
	Address   string          `json:"address" doc:"The other service's address; empty for Claude."`
	Model     string          `json:"model"`
	KeySaved  bool            `json:"key_saved" doc:"Whether a key is saved. It is never answered."`
	Service   string          `json:"service" doc:"The service's name: Claude (Anthropic), or the other service's host."`
	Local     bool            `json:"local" doc:"Whether the address is loopback, so the text stays on this server."`
	Revision  uint64          `json:"revision" doc:"The settings' revision, which a save names as expected_revision."`
	Automatic []AIHelpWebsite `json:"automatic" doc:"The websites where AI help may raise PHP limits by itself. A save ends that on all of them: it was agreed to for the settings before."`
}

// AIHelpBody is a save, or with off turning AI help off.
type AIHelpBody struct {
	Kind             string  `json:"kind,omitempty"`
	Address          string  `json:"address,omitempty"`
	Key              *string `json:"key,omitempty" doc:"Leave out to keep the saved one, which is refused when the service or its address changes."`
	Model            string  `json:"model,omitempty"`
	Off              bool    `json:"off,omitempty" doc:"Turn AI help off and forget the key."`
	ExpectedRevision *uint64 `json:"expected_revision"`
}

// AIHelpModels is what the service lists.
type AIHelpModels struct {
	Models []string `json:"models"`
}

type aiHelpInput struct{ Body AIHelpBody }
type aiHelpOutput struct{ Body AIHelp }
type aiHelpModelsInput struct {
	Body struct {
		Kind    string  `json:"kind"`
		Address string  `json:"address,omitempty"`
		Key     *string `json:"key,omitempty"`
	}
}
type aiHelpModelsOutput struct{ Body AIHelpModels }

const (
	aiHelpUnavailable = "This panel was started without a place to keep the AI help settings, so AI help cannot be used. Restart Sifruno; if it keeps happening, check the Sifruno service log."
	aiHelpUnreadable  = "The AI help settings could not be read: the file that keeps them is damaged, so nothing was sent or changed. Move the file named under Technical details out of the way, then set AI help up again."
	aiHelpUnwritable  = "The AI help settings could not be saved: the panel could not write the file that keeps them. Nothing was changed. Check that the server has free disk space, then save again."
	aiHelpStale       = "Someone saved these settings after this page loaded them, so nothing was changed. Reload to see what is saved now, then make your change again."
	aiHelpBusy        = "An AI help request of yours is still running, so this one was not sent. Wait for it to end, then try again."
	aiHelpTooMany     = "This server has asked AI help 20 times in the last hour, its limit, so nothing was sent. Try again later."
	aiHelpPerHour     = 20
)

// aiHelpProblems says each way a request can fail: what happened, why, and
// what to do next. The service's own words go under Technical details only.
var aiHelpProblems = map[string]string{
	aihelp.ErrorKey:         "The service refused the key, so nothing was answered. Check the key with whoever gave it, then enter it again under Settings, AI help.",
	aihelp.ErrorCredit:      "The service says there is no credit left, or a spending limit is reached. Add credit or raise the limit in your account with the service, then try again.",
	aihelp.ErrorBusy:        "The service has too many requests right now, from your account or from everyone. Wait a few minutes, then try again.",
	aihelp.ErrorModel:       "The service does not have this model, or nothing answers at that address. Under Settings, AI help, check the address and pick a model from the list again.",
	aihelp.ErrorUnreachable: "The service did not answer. Check that it runs and that this server can reach it, then try again.",
	aihelp.ErrorBlocked:     "The panel does not connect to that address, so nothing was sent. Enter another address under Settings, AI help.",
	aihelp.ErrorPort:        "The panel does not connect to that port on this server, so nothing was sent. The ports of the system, the panel, the web, database, DNS and mail servers and of websites' own programs are refused. Run the model on another port, such as 11434.",
	aihelp.ErrorRefused:     "The model declined to answer. Nothing on the server was changed. Read the log lines yourself, or pick another model under Settings, AI help.",
	aihelp.ErrorTooLong:     "The model used all its room before it wrote an answer. Try again, or pick another model under Settings, AI help.",
	aihelp.ErrorReply:       "The service answered, but not with anything the panel can show. Check that the address is a service that speaks the OpenAI chat format, then try again.",
}

func aiHelpFailed(err error) error {
	var e *aihelp.Error
	if errors.As(err, &e) && aiHelpProblems[e.Kind] != "" {
		return huma.Error502BadGateway(aiHelpProblems[e.Kind], errors.New(e.Technical))
	}
	return huma.Error502BadGateway(aiHelpProblems[aihelp.ErrorReply])
}

// aiHelpSettingsError words a refused save or connection.
func aiHelpSettingsError(o Options, err error) error {
	var field *aihelp.FieldError
	switch {
	case errors.As(err, &field):
		labels := map[string]string{"kind": "The service", "address": "The address", "key": "The key", "model": "The model"}
		return huma.Error422UnprocessableEntity(labels[field.Field]+" "+field.Reason+" Nothing was saved or sent.", &huma.ErrorDetail{Location: "body." + field.Field, Message: "aihelp: " + field.Field + " failed the check"})
	case errors.Is(err, aihelp.ErrStale):
		return huma.Error409Conflict(aiHelpStale)
	case errors.Is(err, aihelp.ErrUnreadable):
		return huma.Error503ServiceUnavailable(aiHelpUnreadable, errors.New(o.AIHelp.Path()))
	}
	return huma.Error503ServiceUnavailable(aiHelpUnwritable)
}

// aiHelpState is what the routes share: the requests running and made, and
// the previews waiting to be sent.
type aiHelpState struct {
	mu       sync.Mutex
	running  map[string]bool
	sent     []time.Time
	previews map[string]aiHelpPreview
}

// forget drops the previews that wait: AI help was turned off.
func (s *aiHelpState) forget() {
	s.mu.Lock()
	clear(s.previews)
	s.mu.Unlock()
}

// begin takes the admin's one place; counted also takes one of the server's
// sends for the hour. end gives the place back.
func (s *aiHelpState) begin(admin string, counted bool) (end func(), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[admin] {
		return nil, huma.Error429TooManyRequests(aiHelpBusy)
	}
	if counted {
		if s.fullLocked() {
			return nil, huma.Error429TooManyRequests(aiHelpTooMany)
		}
		s.sent = append(s.sent, time.Now())
	}
	s.running[admin] = true
	return func() {
		s.mu.Lock()
		delete(s.running, admin)
		s.mu.Unlock()
	}, nil
}

// full reports whether the server's sends for the hour are used up.
func (s *aiHelpState) full() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fullLocked()
}

func (s *aiHelpState) fullLocked() bool {
	s.sent = slices.DeleteFunc(s.sent, func(at time.Time) bool { return time.Since(at) >= time.Hour })
	return len(s.sent) >= aiHelpPerHour
}

// aiHelpAdmin refuses anyone but an admin's own session (the second lock:
// the customer table and the token check already did), a panel without the
// store, and names the admin for the one-at-a-time rule.
func aiHelpAdmin(ctx context.Context, o Options) (string, error) {
	if o.AIHelp == nil {
		return "", huma.Error503ServiceUnavailable(aiHelpUnavailable)
	}
	p, admitted := requestPrincipal(ctx)
	if !admitted || p.Restricted() || p.TokenID != "" {
		return "", huma.Error403Forbidden("Only an admin of this server can use AI help, so nothing was shown, changed or sent. Sign in as an admin, then try again.")
	}
	return p.Admin, nil
}

func registerAIHelp(a huma.API, o Options) {
	state := &aiHelpState{running: map[string]bool{}, previews: map[string]aiHelpPreview{}}
	client := o.AIHelpClient
	if client == nil {
		client = &aihelp.Client{}
	}
	view := func(s aihelp.Settings) *aiHelpOutput {
		v := s.View()
		out := AIHelp{On: s.On(), Kind: v.Kind, Address: v.Address, Model: v.Model, KeySaved: v.KeySaved, Revision: v.Revision}
		if s.On() {
			out.Service, out.Local = s.Service(), s.Local()
		}
		out.Automatic = o.AIHelpAuto.websites()
		return &aiHelpOutput{Body: out}
	}
	huma.Register(a, huma.Operation{OperationID: "get-ai-help", Method: http.MethodGet, Path: aiHelpPath, SkipValidateParams: true,
		Summary:     "Whether AI help is on, and with which service",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403; no session: 401). The key is never answered, only whether one is saved."},
		func(ctx context.Context, _ *struct{}) (*aiHelpOutput, error) {
			if _, err := aiHelpAdmin(ctx, o); err != nil {
				return nil, err
			}
			s, err := o.AIHelp.Read()
			if err != nil {
				return nil, aiHelpSettingsError(o, err)
			}
			return view(s), nil
		})

	huma.Register(a, huma.Operation{OperationID: "save-ai-help", Method: http.MethodPost, Path: aiHelpPath, MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Turn AI help on, change it, or turn it off",
		Description: "An admin's own session only, with Origin and the CSRF header. Takes kind (claude or other), address (other only), key, model and expected_revision; key may be left out to keep the saved one while the service and address stay as they are. off: true turns AI help off and forgets the key. A field that cannot be saved: 422. A newer saved setting is kept (409). A save, and turning AI help off, also stop it from raising PHP limits by itself on every website where that was on. Nothing is sent."},
		func(ctx context.Context, in *aiHelpInput) (*aiHelpOutput, error) {
			if _, err := aiHelpAdmin(ctx, o); err != nil {
				return nil, err
			}
			b := in.Body
			if b.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity("The save did not say which saved settings it replaces, so nothing was saved. Reload the page, then save again.")
			}
			before, err := o.AIHelp.Read()
			if err != nil {
				return nil, aiHelpSettingsError(o, err)
			}
			var saved aihelp.Settings
			if b.Off {
				noteActivityVariant(ctx, "off")
				saved, err = o.AIHelp.TurnOff(*b.ExpectedRevision)
				if err == nil {
					state.forget()
				}
			} else {
				if !before.On() {
					noteActivityVariant(ctx, "on")
				}
				saved, err = o.AIHelp.Save(aihelp.Change{Kind: b.Kind, Address: b.Address, Model: b.Model, Key: b.Key}, *b.ExpectedRevision)
			}
			if err != nil {
				return nil, aiHelpSettingsError(o, err)
			}
			// Admins let it raise limits by itself for the settings before.
			o.AIHelpAuto.settingsSaved()
			return view(saved), nil
		})

	huma.Register(a, huma.Operation{OperationID: "load-ai-help-models", Method: http.MethodPost, Path: aiHelpModelsPath, MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Ask a service which models it has",
		Description: "An admin's own session only, with Origin and the CSRF header. Takes kind, address and key as a save does, saves nothing, and asks that service for its list (GET /v1/models), waiting at most 10 seconds. No log text is sent."},
		func(ctx context.Context, in *aiHelpModelsInput) (*aiHelpModelsOutput, error) {
			admin, err := aiHelpAdmin(ctx, o)
			if err != nil {
				return nil, err
			}
			s, err := o.AIHelp.Connection(aihelp.Change{Kind: in.Body.Kind, Address: in.Body.Address, Key: in.Body.Key})
			if err != nil {
				return nil, aiHelpSettingsError(o, err)
			}
			end, err := state.begin(admin, false)
			if err != nil {
				return nil, err
			}
			defer end()
			models, err := client.Models(ctx, s)
			if err != nil {
				return nil, aiHelpFailed(err)
			}
			return &aiHelpModelsOutput{Body: AIHelpModels{Models: models}}, nil
		})

	registerAIHelpExplain(a, o, client, state)
	if o.AIHelpAuto != nil {
		o.AIHelpAuto.attach(o, client, state)
	}
	registerAIHelpAutomatic(a, o)
}
