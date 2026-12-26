package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/phplimits"
)

// How far a customer may change its own websites' PHP settings
// (internal/phplimits): an admin saves, on Settings, the highest value for
// each of the six settings a website's page can change. One without a value
// is the admin's alone, and until any is saved all six are. Both routes are
// for an admin's own session (customer_routes.go); an API token is refused
// (tokenRefusedPHPLimits). What a customer may do with one website follows
// from the record in customerPHP below, for the read and the change of
// website_php_settings.go alike.

const phpLimitsPath = "/api/v1/websites/php-limits"

// PHPLimits is the record as the panel shows it. Revision 0: never saved.
type PHPLimits struct {
	MemoryLimit       string `json:"memory_limit" doc:"The highest memory_limit a customer may set, never more than its website's memory; empty: only an admin changes it. The other settings are the same."`
	UploadMaxFilesize string `json:"upload_max_filesize"`
	PostMaxSize       string `json:"post_max_size"`
	MaxExecutionTime  string `json:"max_execution_time" doc:"In seconds."`
	MaxInputTime      string `json:"max_input_time" doc:"In seconds."`
	MaxInputVars      string `json:"max_input_vars"`
	Revision          uint64 `json:"revision" doc:"The saved record's revision, which a save names as expected_revision; 0 when never saved."`
}

// PHPLimitsBody is a save: the whole record, and the revision it replaces.
type PHPLimitsBody struct {
	MemoryLimit       string  `json:"memory_limit" doc:"32M to 65536M, or empty: only an admin changes this setting. A size is 1 to 5 digits, the first not 0, then K, M or G."`
	UploadMaxFilesize string  `json:"upload_max_filesize" doc:"1M to 2G, or empty."`
	PostMaxSize       string  `json:"post_max_size" doc:"1M to 2G and at least upload_max_filesize when both are given, or empty."`
	MaxExecutionTime  string  `json:"max_execution_time" doc:"1 to 3600 seconds, or empty."`
	MaxInputTime      string  `json:"max_input_time" doc:"1 to 3600 seconds, or empty."`
	MaxInputVars      string  `json:"max_input_vars" doc:"100 to 100000, or empty."`
	ExpectedRevision  *uint64 `json:"expected_revision" doc:"The revision GET answered; a save over a newer one is refused (409)."`
}
type phpLimitsInput struct{ Body PHPLimitsBody }
type phpLimitsOutput struct{ Body PHPLimits }

// phpLimitsFields are the save's keys for prepareStrictJSON.
var phpLimitsFields = []wizardField{{name: "memory_limit"}, {name: "upload_max_filesize"}, {name: "post_max_size"}, {name: "max_execution_time"}, {name: "max_input_time"}, {name: "max_input_vars"}, {name: "expected_revision", whole: true}}

func allowedPHPLimitsMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == phpLimitsPath
}

func preparePHPLimitsJSON(w http.ResponseWriter, r *http.Request) bool {
	return prepareStrictJSON(w, r, phpLimitsFields)
}

// tokenRefusedPHPLimits is true on the limits' routes, which an API token
// may neither read nor change: what customers may do is the admin's to
// decide in the panel, and a billing system never needs it.
func tokenRefusedPHPLimits(p string) bool { return p == phpLimitsPath }

const (
	phpLimitsUnavailable = "This panel was started without a place to keep what customers may change, so it cannot be shown or saved. Restart Sifruno; if it keeps happening, check the Sifruno service log."
	phpLimitsStale       = "Someone saved these limits after this page loaded them, so nothing was changed. Reload to see what is saved now, then make your change again."
	phpLimitsUnwritable  = "The limits could not be saved: the panel could not write the file that keeps them. Nothing was changed. Check that the server has free disk space, then save again."
	phpLimitsNoRevision  = "The save did not say which saved limits it replaces, so nothing was saved. Reload the page, then save again."

	// What a customer reads on its website's page.
	phpSettingsHostOnly   = "The PHP settings of this website are not open to you, so nothing changed. Whoever runs this server can change them."
	phpSettingsCustomerNo = "The web server did not accept these PHP settings, so nothing changed. Ask whoever runs this server to check the web server."
)

// phpLimitsUnreadable is the answer when the file is damaged.
func phpLimitsUnreadable(store *phplimits.Store, err error, saving bool) error {
	outcome := "Nothing was changed"
	if saving {
		outcome = "Nothing was saved, so the damaged file is kept for you to look at"
	}
	return huma.Error503ServiceUnavailable("The limits could not be read: the file that keeps them is damaged, so customers can change no PHP setting. "+outcome+". Move the file named under Technical details out of the way, then enter the limits again and save.", errors.New(store.Path()+": "+err.Error()))
}

func phpLimitsAnswer(s phplimits.Saved) *phpLimitsOutput {
	l := s.Limits
	return &phpLimitsOutput{Body: PHPLimits{MemoryLimit: l["memory_limit"], UploadMaxFilesize: l["upload_max_filesize"], PostMaxSize: l["post_max_size"], MaxExecutionTime: l["max_execution_time"], MaxInputTime: l["max_input_time"], MaxInputVars: l["max_input_vars"], Revision: s.Revision}}
}

func registerPHPLimits(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-php-limits", Method: http.MethodGet, Path: phpLimitsPath, SkipValidateParams: true,
		Summary:     "How far customers may change PHP settings",
		Description: "An admin's own session only (a customer's, or an admin's viewing as a customer: 403; an API token: 403). The highest value a customer may set for each PHP setting of its own websites; an empty one is the admin's alone."},
		func(ctx context.Context, _ *struct{}) (*phpLimitsOutput, error) {
			if o.PHPLimits == nil {
				return nil, huma.Error503ServiceUnavailable(phpLimitsUnavailable)
			}
			saved, err := o.PHPLimits.Read()
			if err != nil {
				return nil, phpLimitsUnreadable(o.PHPLimits, err, false)
			}
			return phpLimitsAnswer(saved), nil
		})

	huma.Register(a, huma.Operation{OperationID: "save-php-limits", Method: http.MethodPost, Path: phpLimitsPath, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Save how far customers may change PHP settings",
		Description: "An admin's own session only, with Origin and the CSRF header (a customer's, or an admin's viewing as a customer: 403; an API token: 403). Takes the whole record and the revision it replaces; a newer saved record is kept (409). A value outside the setting's own range is refused (422). What a website runs with does not change: a customer keeps a higher value it already has until it changes that setting."},
		func(ctx context.Context, in *phpLimitsInput) (*phpLimitsOutput, error) {
			if o.PHPLimits == nil {
				return nil, huma.Error503ServiceUnavailable(phpLimitsUnavailable)
			}
			if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
				return nil, huma.Error403Forbidden("Only an admin of this server can decide what customers may change, so nothing was saved. Sign in as an admin, then try again.")
			}
			b := in.Body
			if b.ExpectedRevision == nil {
				return nil, huma.Error422UnprocessableEntity(phpLimitsNoRevision)
			}
			saved, err := o.PHPLimits.Save(phplimits.Limits{"memory_limit": b.MemoryLimit, "upload_max_filesize": b.UploadMaxFilesize, "post_max_size": b.PostMaxSize, "max_execution_time": b.MaxExecutionTime, "max_input_time": b.MaxInputTime, "max_input_vars": b.MaxInputVars}, *b.ExpectedRevision)
			var value *phplimits.ValueError
			switch {
			case errors.As(err, &value):
				return nil, huma.Error422UnprocessableEntity(value.Reason+" Nothing was saved. Correct it, then save again.", &huma.ErrorDetail{Location: "body." + value.Name, Message: value.Reason})
			case errors.Is(err, phplimits.ErrStale):
				return nil, huma.Error409Conflict(phpLimitsStale)
			case errors.Is(err, phplimits.ErrUnreadable):
				return nil, phpLimitsUnreadable(o.PHPLimits, err, true)
			case err != nil:
				return nil, huma.Error503ServiceUnavailable(phpLimitsUnwritable, errors.New("phplimits: "+err.Error()))
			}
			return phpLimitsAnswer(saved), nil
		})
}

// customerPHP is what a customer, or an admin viewing as one, may change of
// a website's PHP settings: the record as saved now, or one without limits
// when there is none or it cannot be read. A setting the old server locked
// (php_admin_value) stays the admin's.
func customerPHP(store *phplimits.Store) phplimits.Saved {
	if store == nil {
		return phplimits.Saved{}
	}
	saved, err := store.Read()
	if err != nil {
		return phplimits.Saved{}
	}
	return saved
}

// movedPHP is what the website would run with, had nothing been set on its
// page: the values the move carried, by name.
func movedPHP(view hostaccounts.PHPSettingsView) map[string]string {
	view.Panel = nil
	moved := map[string]string{}
	for _, s := range view.InEffect() {
		moved[s.Name] = s.Value
	}
	return moved
}

// forCustomer narrows an answer to what a customer may change: Editable
// holds only those names, and Limits the highest value of each.
func (v WebsitePHPSettings) forCustomer(saved phplimits.Saved) WebsitePHPSettings {
	limits := saved.Limits
	v.LimitsRevision = &saved.Revision
	locked := map[string]bool{}
	for _, s := range v.Settings {
		locked[s.Name] = s.Locked
	}
	v.Editable, v.Limits = []string{}, []WebsitePHPLimit{}
	for _, name := range hostaccounts.PHPSettingNames {
		limit := limits[name]
		if limit == "" || locked[name] {
			continue
		}
		if name == "memory_limit" && hostaccounts.PHPSettingOver(name, limit, v.MemoryLimitMax) {
			limit = v.MemoryLimitMax
		}
		v.Editable = append(v.Editable, name)
		v.Limits = append(v.Limits, WebsitePHPLimit{Name: name, Value: limit})
	}
	return v
}

// customerPHPSet is the whole set a customer's change makes: what it sent,
// each setting one it may change and no higher than its limit, then every
// setting of the page's set that is not the customer's to change, as it is.
// A value the website has already may stay, also above the limit. One that is
// cleared goes back to the move's value, so it is not cleared when that is
// above the limit; its problem has Index -1 and the setting's name as Field.
// view is the answer forCustomer gave, moved what movedPHP gave.
func customerPHPSet(sent []hostaccounts.PHPSettingInput, view WebsitePHPSettings, moved map[string]string) ([]hostaccounts.PHPSettingInput, []hostaccounts.PHPSettingProblem) {
	limit := map[string]string{}
	for _, l := range view.Limits {
		limit[l.Name] = l.Value
	}
	have := map[string]string{}
	for _, s := range view.Settings {
		if s.Source == "panel" {
			have[s.Name] = s.Value
		}
	}
	var problems []hostaccounts.PHPSettingProblem
	for i, s := range sent {
		highest, mine := limit[s.Name]
		switch {
		case !mine:
			problems = append(problems, hostaccounts.PHPSettingProblem{Index: i, Field: "name", Value: s.Name, Message: "This setting is not open to you. Whoever runs this server can change it."})
		case strings.EqualFold(s.Value, have[s.Name]):
		case hostaccounts.PHPSettingOver(s.Name, s.Value, highest):
			problems = append(problems, hostaccounts.PHPSettingProblem{Index: i, Field: "value", Value: s.Value, Message: fmt.Sprintf("%s can be at most %s here. Whoever runs this server can allow more.", s.Name, highest)})
		}
	}
	set := append([]hostaccounts.PHPSettingInput{}, sent...)
	for _, name := range hostaccounts.PHPSettingNames {
		highest, mine := limit[name]
		before, carried := moved[name]
		switch {
		case have[name] == "":
		case !mine:
			set = append(set, hostaccounts.PHPSettingInput{Name: name, Value: have[name]})
		case carried && hostaccounts.PHPSettingOver(name, before, highest) && !slices.ContainsFunc(sent, func(s hostaccounts.PHPSettingInput) bool { return s.Name == name }):
			problems = append(problems, hostaccounts.PHPSettingProblem{Index: -1, Field: name, Value: before, Message: fmt.Sprintf("Left empty, %s goes back to %s, which the website's move brought and which is more than you may set. Enter a value up to %s. Whoever runs this server can allow more.", name, before, highest)})
		}
	}
	return set, problems
}

// keptPHPProblems checks the whole set a customer's change makes, of which
// it sent the first n. Those are right by themselves, so what is left is a
// largest form post and a largest upload that do not go together, one of
// them the admin's; the message is on the one the customer sent.
func keptPHPProblems(set []hostaccounts.PHPSettingInput, n, memoryMiB int) []hostaccounts.PHPSettingProblem {
	problems := hostaccounts.CheckPHPSettingsInput(set, memoryMiB)
	for i, p := range problems {
		if p.Index < n {
			continue
		}
		for j, s := range set[:n] {
			if s.Name == "upload_max_filesize" {
				problems[i] = hostaccounts.PHPSettingProblem{Index: j, Field: "value", Value: s.Value, Message: "upload_max_filesize can be at most post_max_size (" + p.Value + "): a file upload is sent inside a post. Whoever runs this server can raise post_max_size."}
			}
		}
	}
	return problems
}
