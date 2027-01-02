package hostaccounts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"sifruno/internal/olsweb"
)

// The php_settings operation sets a live site's PHP limits from its page:
// memory, upload and post sizes, run and input times, and input variables.
// The broker records the set the panel asked for apart from the settings a
// move carried (the folders set, folders.go), journaled like an "Always use
// HTTPS" change, and olsweb renders both from that record in the vhost's
// phpIniOverride block (web.go): each setting the panel set replaces the
// moved one of the same name, a setting the old server locked stays locked
// with the panel's value, and memory_limit is never more than the account's
// memory. No config text comes from the caller: each value is checked here
// against a fixed list of names and ranges, and stored in one form.

// PHPSettingNames are the settings a website's page can change, in the order
// the page lists them.
var PHPSettingNames = []string{"memory_limit", "upload_max_filesize", "post_max_size", "max_execution_time", "max_input_time", "max_input_vars"}

// IsPHPSettingName reports whether name is one of PHPSettingNames.
func IsPHPSettingName(name string) bool { return slices.Contains(PHPSettingNames, name) }

// MaxMemoryMiB is the most memory an account can have, and so the highest
// memory_limit a website can.
const MaxMemoryMiB = maxLimitMemoryMiB

// PHPSettingInput is one setting to set: a name from PHPSettingNames and its
// value as PHP reads it. A size is 1 to 5 digits, the first not 0, then K, M
// or G in either case (stored upper case); a time or a count is plain
// digits, the first not 0. PHP reads a number that starts with 0 as octal,
// so 064M would be 52M; it is refused rather than guessed.
type PHPSettingInput struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// PHPSettingsInput replaces the panel's whole set: each setting listed is
// set, and a setting left out goes back to what the move set, or to PHP's
// default. An empty list clears them all; a list left out is refused.
type PHPSettingsInput struct {
	Settings         []PHPSettingInput `json:"settings"`
	ExpectedRevision uint64            `json:"expected_revision"`
	Reason           string            `json:"reason"`
}

// PHPSettingsView is what a site's PHP settings are made of: the account's
// revision and memory (MiB, which bounds memory_limit), the settings a move
// carried (Admin: the old server locked it), and the set the panel set, each
// sorted by name. A change in flight counts as done, as webSites renders it.
type PHPSettingsView struct {
	AccountID string              `json:"account_id"`
	Revision  uint64              `json:"revision"`
	MemoryMiB int                 `json:"memory_mib"`
	Moved     []olsweb.PHPSetting `json:"moved"`
	Panel     []olsweb.PHPSetting `json:"panel"`
}

// PHPSettingInEffect is one setting a site runs with: Source is "panel" when
// the panel set it, else "move"; Locked when the old server locked it, so
// the site's own code cannot change it.
type PHPSettingInEffect struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Source string `json:"source"`
	Locked bool   `json:"locked"`
}

// PHPSettingsService is implemented by the client; the broker serves it from
// its store. The answer to a change is the account at its new revision.
type PHPSettingsService interface {
	PHPSettings(ctx context.Context, id string) (PHPSettingsView, error)
	SetPHPSettings(ctx context.Context, id string, in PHPSettingsInput, actor string) (Account, error)
}

// PHPSettingProblem is one entry of a set that cannot be used: its place in
// the list sent, the field that is wrong ("name" or "value"), what was sent
// there, and a sentence saying what it must be.
type PHPSettingProblem struct {
	Index   int
	Field   string
	Value   string
	Message string
}

// phpSettingRule is one name's kind and range: bytes for a size, the number
// itself otherwise. memory_limit's highest is the account's memory.
type phpSettingRule struct {
	kind     string
	min, max int64
}

var phpSettingRules = map[string]phpSettingRule{
	"memory_limit":        {kind: "size", min: 32 << 20},
	"upload_max_filesize": {kind: "size", min: 1 << 20, max: 2 << 30},
	"post_max_size":       {kind: "size", min: 1 << 20, max: 2 << 30},
	"max_execution_time":  {kind: "seconds", min: 1, max: 3600},
	"max_input_time":      {kind: "seconds", min: 1, max: 3600},
	"max_input_vars":      {kind: "count", min: 100, max: 100000},
}

var (
	panelPHPSize   = regexp.MustCompile(`^([1-9][0-9]{0,4})([KkMmGg])$`)
	panelPHPNumber = regexp.MustCompile(`^[1-9][0-9]{0,5}$`)

	phpSettingsDigestPattern = regexp.MustCompile(`^php_settings=[0-9a-f]{64}$`)
)

// maxPanelPHPBytes bounds a set as the record holds it: six settings, each
// with its longest value, fit in a few hundred bytes.
const maxPanelPHPBytes = 1 << 10

// panelPHPBytes reads a size the panel accepts, in bytes.
func panelPHPBytes(v string) (int64, bool) {
	m := panelPHPSize.FindStringSubmatch(v)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	switch m[2] {
	case "K", "k":
		return n << 10, true
	case "M", "m":
		return n << 20, true
	default:
		return n << 30, true
	}
}

// sizeWords writes a bound of whole MiB as a size: in G when it is a whole
// number of GiB, else in M.
func sizeWords(b int64) string {
	if b >= 1<<30 && b%(1<<30) == 0 {
		return strconv.FormatInt(b>>30, 10) + "G"
	}
	return strconv.FormatInt(b>>20, 10) + "M"
}

// MemoryLimitMax is the highest memory_limit an account whose memory is
// memoryMiB can have, written as the vhost writes a capped one.
func MemoryLimitMax(memoryMiB int) string { return strconv.Itoa(memoryMiB) + "M" }

// PHPSettingOver reports whether value is higher than limit, both in the
// form CheckPHPSettingsInput takes for name. A value or a limit in another
// form is over: what cannot be compared is not allowed.
func PHPSettingOver(name, value, limit string) bool {
	rule, known := phpSettingRules[name]
	if !known {
		return true
	}
	if rule.kind == "size" {
		v, okValue := panelPHPBytes(value)
		l, okLimit := panelPHPBytes(limit)
		return !okValue || !okLimit || v > l
	}
	if !panelPHPNumber.MatchString(value) || !panelPHPNumber.MatchString(limit) {
		return true
	}
	v, _ := strconv.ParseInt(value, 10, 64)
	l, _ := strconv.ParseInt(limit, 10, 64)
	return v > l
}

// CheckPHPSettingsInput checks a set for an account whose memory is
// memoryMiB, as the broker does before it records one: each name once and
// from PHPSettingNames, each value in its form and range, and post_max_size
// at least upload_max_filesize when both are in the set. It answers one
// problem for each entry that is wrong, in the order sent; none for a set
// that can be used.
func CheckPHPSettingsInput(settings []PHPSettingInput, memoryMiB int) []PHPSettingProblem {
	problems := []PHPSettingProblem{}
	seen := map[string]bool{}
	sizes := map[string]int64{}
	index := map[string]int{}
	for i, s := range settings {
		rule, known := phpSettingRules[s.Name]
		switch {
		case !known:
			problems = append(problems, PHPSettingProblem{Index: i, Field: "name", Value: s.Name, Message: "This is not a PHP setting the website's page can change. It can change " + strings.Join(PHPSettingNames[:len(PHPSettingNames)-1], ", ") + " and " + PHPSettingNames[len(PHPSettingNames)-1] + "."})
			continue
		case seen[s.Name]:
			problems = append(problems, PHPSettingProblem{Index: i, Field: "name", Value: s.Name, Message: s.Name + " is listed more than once. List each setting once."})
			continue
		}
		seen[s.Name] = true
		if message := phpSettingValueProblem(s.Name, s.Value, rule, memoryMiB); message != "" {
			problems = append(problems, PHPSettingProblem{Index: i, Field: "value", Value: s.Value, Message: message})
			continue
		}
		if rule.kind == "size" {
			sizes[s.Name], _ = panelPHPBytes(s.Value)
			index[s.Name] = i
		}
	}
	upload, hasUpload := sizes["upload_max_filesize"]
	post, hasPost := sizes["post_max_size"]
	if hasUpload && hasPost && post < upload {
		i := index["post_max_size"]
		problems = append(problems, PHPSettingProblem{Index: i, Field: "value", Value: settings[i].Value, Message: "post_max_size must be at least upload_max_filesize (" + strings.ToUpper(settings[index["upload_max_filesize"]].Value) + "): a file upload is sent inside a post."})
		slices.SortStableFunc(problems, func(a, b PHPSettingProblem) int { return a.Index - b.Index })
	}
	return problems
}

// phpSettingValueProblem says what a value must be, or "" when it is one
// the name takes.
func phpSettingValueProblem(name, value string, rule phpSettingRule, memoryMiB int) string {
	switch rule.kind {
	case "size":
		low, high := rule.min, rule.max
		highWords, note := sizeWords(high), ""
		if name == "memory_limit" {
			high, highWords, note = int64(memoryMiB)<<20, MemoryLimitMax(memoryMiB), " (this website's memory)"
		}
		message := fmt.Sprintf("%s must be from %s to %s%s.", name, sizeWords(low), highWords, note)
		b, ok := panelPHPBytes(value)
		if !ok {
			return message + " Write it as a whole number with no leading zero, then K, M or G, such as 256M."
		}
		if b < low || b > high {
			return message
		}
	case "seconds", "count":
		message := fmt.Sprintf("%s must be from %d to %d seconds.", name, rule.min, rule.max)
		hint := " Write it as a whole number of seconds with no leading zero, such as 120."
		if rule.kind == "count" {
			message = fmt.Sprintf("%s must be from %d to %d.", name, rule.min, rule.max)
			hint = " Write it as a whole number with no leading zero, such as 3000."
		}
		if !panelPHPNumber.MatchString(value) {
			return message + hint
		}
		if n, _ := strconv.ParseInt(value, 10, 64); n < rule.min || n > rule.max {
			return message
		}
	}
	return ""
}

// normalizePanelPHP is a set that passed CheckPHPSettingsInput in the
// record's form: sorted by name, each size's unit upper case, none locked.
func normalizePanelPHP(settings []PHPSettingInput) []olsweb.PHPSetting {
	out := make([]olsweb.PHPSetting, 0, len(settings))
	for _, s := range settings {
		value := s.Value
		if phpSettingRules[s.Name].kind == "size" {
			value = strings.ToUpper(value)
		}
		out = append(out, olsweb.PHPSetting{Name: s.Name, Value: value})
	}
	slices.SortFunc(out, func(a, b olsweb.PHPSetting) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// encodePanelPHP is the record's form of a normalized set: empty for none,
// else its JSON.
func encodePanelPHP(settings []olsweb.PHPSetting) string {
	if len(settings) == 0 {
		return ""
	}
	b, err := json.Marshal(settings)
	if err != nil {
		return ""
	}
	return string(b)
}

// decodePanelPHP reads a record's set, which must be in canonical form and
// one CheckPHPSettingsInput accepts for an account with the largest memory a
// plan may give: a plan can lower the memory after the set was recorded, and
// the vhost then writes the lower one (sitePHP).
func decodePanelPHP(encoded string) ([]olsweb.PHPSetting, bool) {
	if encoded == "" {
		return []olsweb.PHPSetting{}, true
	}
	if len(encoded) > maxPanelPHPBytes {
		return nil, false
	}
	d := json.NewDecoder(strings.NewReader(encoded))
	d.DisallowUnknownFields()
	var settings []olsweb.PHPSetting
	if d.Decode(&settings) != nil || d.More() || len(settings) == 0 {
		return nil, false
	}
	in := make([]PHPSettingInput, len(settings))
	for i, s := range settings {
		if s.Flag || s.Admin {
			return nil, false
		}
		in[i] = PHPSettingInput{Name: s.Name, Value: s.Value}
	}
	if len(CheckPHPSettingsInput(in, maxLimitMemoryMiB)) != 0 || encodePanelPHP(normalizePanelPHP(in)) != encoded {
		return nil, false
	}
	return settings, true
}

func validStoredPanelPHP(encoded string) bool {
	_, ok := decodePanelPHP(encoded)
	return ok
}

// phpSettingsDigest is the journal target of a php_settings operation.
func phpSettingsDigest(encoded string) string {
	sum := sha256.Sum256([]byte(encoded))
	return "php_settings=" + hex.EncodeToString(sum[:])
}

// recordPanelPHP is the panel's set a record applies now: the one an
// unfinished php_settings operation installs, or the recorded one. records()
// has checked both, so a decode failure here yields none.
func recordPanelPHP(r record) []olsweb.PHPSetting {
	encoded := r.PHPSettings
	if r.Pending != nil && r.Pending.Action == "php_settings" {
		encoded = r.PHPSettingsNext
	}
	settings, ok := decodePanelPHP(encoded)
	if !ok {
		return []olsweb.PHPSetting{}
	}
	return settings
}

// mergePHPSettings is a site's PHP settings with the panel's set over the
// move's, sorted by name as olsweb writes them: a panel setting replaces the
// moved one of the same name and keeps its lock, since the old server's
// administrator locked that name, and a setting only the panel set is
// written unlocked. With no panel set the move's settings are kept as they
// are. sitePHP then bounds memory_limit by the account's memory.
func mergePHPSettings(moved, panel []olsweb.PHPSetting) []olsweb.PHPSetting {
	if len(panel) == 0 {
		return moved
	}
	out := slices.Clone(moved)
	for _, p := range panel {
		at := slices.IndexFunc(out, func(s olsweb.PHPSetting) bool { return s.Name == p.Name })
		if at < 0 {
			out = append(out, olsweb.PHPSetting{Name: p.Name, Value: p.Value})
			continue
		}
		out[at] = olsweb.PHPSetting{Name: p.Name, Value: p.Value, Admin: out[at].Admin}
	}
	slices.SortFunc(out, func(a, b olsweb.PHPSetting) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// InEffect is what the site runs with, one setting per name, sorted by name:
// the vhost's phpIniOverride as webSites renders it, memory_limit no more
// than the account's memory.
func (v PHPSettingsView) InEffect() []PHPSettingInEffect {
	panel := map[string]bool{}
	for _, p := range v.Panel {
		panel[p.Name] = true
	}
	out := []PHPSettingInEffect{}
	for _, s := range sitePHP(mergePHPSettings(v.Moved, v.Panel), v.MemoryMiB) {
		source := "move"
		if panel[s.Name] {
			source = "panel"
		}
		out = append(out, PHPSettingInEffect{Name: s.Name, Value: s.Value, Source: source, Locked: s.Admin})
	}
	return out
}

func validPHPSettingsInput(in PHPSettingsInput, actor string) bool {
	return in.Settings != nil && len(in.Settings) <= len(PHPSettingNames) && in.ExpectedRevision != 0 && validText(in.Reason, 500) && validText(actor, 120)
}

// validPHPSettingsView checks a view the client was answered for id.
func validPHPSettingsView(v PHPSettingsView, id string) bool {
	if v.AccountID != id || v.Revision == 0 || v.MemoryMiB < minLimitMemoryMiB || v.MemoryMiB > maxLimitMemoryMiB || v.Moved == nil || v.Panel == nil || len(v.Moved) > olsweb.MaxPHPSettings || !validStoredPHP(v.Moved) {
		return false
	}
	_, ok := decodePanelPHP(encodePanelPHP(v.Panel))
	return ok
}

// phpSettings reads an account's PHP settings: the move's and the panel's.
func (s *store) phpSettings(ctx context.Context, id string) (PHPSettingsView, error) {
	if snapshotReentry(ctx, s) {
		return PHPSettingsView{}, ErrConflict
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx == nil || !idPattern.MatchString(id) {
		return PHPSettingsView{}, ErrInvalid
	}
	if s.healthy() != nil {
		return PHPSettingsView{}, ErrUnavailable
	}
	if err := s.refreshed(ctx); err != nil {
		return PHPSettingsView{}, err
	}
	items, err := s.records()
	if err != nil {
		return PHPSettingsView{}, err
	}
	for _, r := range items {
		if r.Account.ID != id {
			continue
		}
		moved := recordProtection(r).PHPSettings
		if moved == nil {
			moved = []olsweb.PHPSetting{}
		}
		return PHPSettingsView{AccountID: id, Revision: r.Account.Revision, MemoryMiB: recordLimits(r).MemoryMiB, Moved: moved, Panel: recordPanelPHP(r)}, nil
	}
	return PHPSettingsView{}, ErrNotFound
}

// setPHPSettings replaces a live site's panel PHP settings, checked,
// journaled and installed as an "Always use HTTPS" change is. The set is
// checked against the account's memory, and the settings the vhost would
// get with it against olsweb's own rules, before anything is journaled.
// After the intent is journaled with the new set, the site list is written,
// tested and reloaded under the web operation's own limit, or restored and
// journaled as rejected, which leaves the account unchanged.
func (s *store) setPHPSettings(ctx context.Context, id string, in PHPSettingsInput, actor string) (Account, error) {
	if snapshotReentry(ctx, s) {
		return Account{}, ErrConflict
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !idPattern.MatchString(id) || !validPHPSettingsInput(in, actor) {
		return Account{}, ErrInvalid
	}
	if s.web == nil {
		return Account{}, ErrUnavailable
	}
	items, err := s.mutationReady(ctx)
	if err != nil {
		return Account{}, err
	}
	index := slices.IndexFunc(items, func(r record) bool { return r.Account.ID == id })
	if index < 0 {
		return Account{}, ErrNotFound
	}
	r := items[index]
	memory := recordLimits(r).MemoryMiB
	if len(CheckPHPSettingsInput(in.Settings, memory)) != 0 {
		return Account{}, ErrInvalid
	}
	panel := normalizePanelPHP(in.Settings)
	encoded := encodePanelPHP(panel)
	if !validStoredPanelPHP(encoded) || olsweb.CheckPHPSettings(sitePHP(mergePHPSettings(recordProtection(r).PHPSettings, panel), memory), memory) != nil {
		return Account{}, ErrInvalid
	}
	// As for domains: a running WordPress install is left alone, and a
	// suspended site keeps its suspended config.
	if r.Account.Revision != in.ExpectedRevision || r.Account.State != "active" || !r.Web.enabled() || s.installing[id] {
		return Account{}, ErrConflict
	}
	// An unchanged set changes nothing; SetWeb repairs a drifted config.
	if r.PHPSettings == encoded {
		return withWeb(r), nil
	}
	if r.Account.Revision == ^uint64(0) {
		return Account{}, recovery("php_settings", r, "revision at its limit", ErrConflict)
	}
	// Two history rows, with room left as historyRoom leaves it for the
	// operations a tenant can reach, so the result can always be journaled.
	if !historyRoom(r, operationRows, false) {
		return Account{}, ErrConflict
	}
	if s.native.Verify(ctx, r) != nil {
		return Account{}, ErrConflict
	}
	r.Pending = &pending{Action: "php_settings", Target: phpSettingsDigest(encoded), Actor: actor, Reason: in.Reason}
	r.PHPSettingsNext = encoded
	next := append([]record(nil), items...)
	next[index] = r
	sites := s.sites(next, "", s.access)
	operationID, e := randomID()
	if e != nil {
		return Account{}, e
	}
	r.Pending.OperationID = operationID
	before := r.Account
	after := r.Account
	after.Revision++
	intent := operationEvent{OperationID: operationID, Action: "php_settings", Status: "intended", Actor: actor, Reason: in.Reason, Before: &before, After: after}
	r, err = s.appendEvent(r, intent)
	if err != nil {
		return Account{}, ErrRecovery
	}
	applyCtx, cancel := webContext(ctx)
	defer cancel()
	switch e := s.native.ApplySites(applyCtx, sites, s.tenantBroken(next, id)); {
	case errors.Is(e, ErrWebRejected):
		operation := *r.Pending
		r.Pending, r.PHPSettingsNext = nil, ""
		if _, e := s.resultEvent(r, operation, "rejected"); e != nil {
			return Account{}, ErrRecovery
		}
		return Account{}, ErrWebRejected
	case e != nil:
		s.recoveryRequired(r, *r.Pending, "site list", e)
		return Account{}, ErrRecovery
	}
	r.PHPSettings, r.PHPSettingsNext = encoded, ""
	r.Account.Revision++
	r.Account.UpdatedAt = time.Now().UTC()
	r.Actor, r.Reason = actor, in.Reason
	operation := *r.Pending
	r.Pending = nil
	if _, e := s.resultEvent(r, operation, "succeeded"); e != nil {
		return Account{}, ErrRecovery
	}
	return withWeb(r), nil
}

// finishPHPSettings finishes an interrupted php_settings operation at start,
// as finishDomains does: the new set was durable before the config changed,
// and installing the site list is idempotent. A config that now fails its
// test ends it rejected, unchanged; any other failure leaves it pending for
// the next start.
func (s *store) finishPHPSettings(ctx context.Context, items []record, r record) error {
	operation := *r.Pending
	applyCtx, cancel := webContext(ctx)
	e := s.native.ApplySites(applyCtx, s.sites(items, "", s.access), s.tenantBroken(items, r.Account.ID))
	cancel()
	switch {
	case errors.Is(e, ErrWebRejected):
		r.Pending, r.PHPSettingsNext = nil, ""
		if _, e := s.resultEvent(r, operation, "rejected"); e != nil {
			return ErrRecovery
		}
		return nil
	case e != nil:
		logRecovery(operation.Action, r, "finish at start", e)
		return nil
	}
	r.PHPSettings, r.PHPSettingsNext = r.PHPSettingsNext, ""
	r.Account.Revision++
	r.Account.UpdatedAt = time.Now().UTC()
	r.Actor, r.Reason = operation.Actor, operation.Reason
	r.Pending = nil
	if _, e := s.resultEvent(r, operation, "reconciled"); e != nil {
		return ErrRecovery
	}
	return nil
}

// PHPSettings reads the site's PHP settings: the move's and the panel's.
func (c *client) PHPSettings(ctx context.Context, id string) (PHPSettingsView, error) {
	if !idPattern.MatchString(id) {
		return PHPSettingsView{}, ErrInvalid
	}
	var out PHPSettingsView
	if err := c.request(ctx, "GET", "/v1/accounts/"+id+"/php-settings", nil, &out); err != nil {
		return PHPSettingsView{}, err
	}
	if !validPHPSettingsView(out, id) {
		return PHPSettingsView{}, ErrUnavailable
	}
	return out, nil
}

// SetPHPSettings asks the broker to replace the site's panel PHP settings.
// The broker checks the set against the account's memory; here it is checked
// against the largest a plan may give. A 422 web_rejected answer means the
// config with the set failed its test and was restored: the account is
// unchanged.
func (c *client) SetPHPSettings(ctx context.Context, id string, in PHPSettingsInput, actor string) (Account, error) {
	if in.Settings == nil {
		// The broker refuses a list left out, so an empty one is sent as [].
		in.Settings = []PHPSettingInput{}
	}
	if !idPattern.MatchString(id) || !validPHPSettingsInput(in, actor) || len(CheckPHPSettingsInput(in.Settings, maxLimitMemoryMiB)) != 0 {
		return Account{}, ErrInvalid
	}
	var out Account
	// The change runs the web apply, which can take minutes on a busy host.
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/php-settings", struct {
		Input PHPSettingsInput `json:"input"`
		Actor string           `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// The panel reaches these through a type assertion.
var _ PHPSettingsService = (*client)(nil)
