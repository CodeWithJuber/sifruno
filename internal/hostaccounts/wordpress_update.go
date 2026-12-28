package hostaccounts

import (
	"bytes"
	"context"
)

// UpdateWordPressInput asks to update parts of an account's live WordPress
// site: its core (with the database upgrade that follows) and the plugins
// and themes named, by their folder names. The revision is the one the
// caller saw, as for the install and the check. A part left out is not
// sent at all: the broker refuses a null value in its input.
type UpdateWordPressInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	Core             bool     `json:"core,omitempty"`
	Plugins          []string `json:"plugins,omitempty"`
	Themes           []string `json:"themes,omitempty"`
}

// UpdateWordPressResult is the core version installed after the update,
// empty when every part was updated but the version could not be read.
type UpdateWordPressResult struct {
	Version string `json:"version"`
}

// WordPressUpdateError says which step of an update failed, with the end of
// what WP-CLI wrote to its error stream (installDetail's form). The steps
// before it finished: their parts are updated.
type WordPressUpdateError struct {
	Step   string `json:"step"`
	Detail string `json:"detail"`
}

func (e *WordPressUpdateError) Error() string { return "the WordPress update stopped at " + e.Step }

// UpdateWordPressService is implemented by the store and the client.
type UpdateWordPressService interface {
	UpdateWordPress(ctx context.Context, id string, in UpdateWordPressInput, actor string) (UpdateWordPressResult, error)
}

// wordpressUpdateTimeout bounds a whole update: downloads from
// wordpress.org, as the install's are. It is the install's limit, so the
// client's slow limit and refreshAfterInstall cover it too.
const wordpressUpdateTimeout = wordpressTimeout

// maxWordPressUpdateNames bounds the plugins and themes one update names
// together, so the largest request (100 names of 100 characters) stays
// under MaxRequestBytes.
const maxWordPressUpdateNames = 100

// wordPressUpdateStepNames is every step an update may report, in order.
var wordPressUpdateStepNames = []string{"installed", "core", "database", "plugins", "themes", "version"}

// wordPressUpdateFailedSteps is every step whose failure the broker reports.
var wordPressUpdateFailedSteps = []string{"core", "database", "plugins", "themes"}

// validUpdateWordPress checks that an update names something to update and
// only wordpress.org folder names, each once. A name cannot start with a
// dash, so WP-CLI never reads one as an option.
func validUpdateWordPress(in UpdateWordPressInput) bool {
	if !in.Core && len(in.Plugins) == 0 && len(in.Themes) == 0 {
		return false
	}
	if len(in.Plugins)+len(in.Themes) > maxWordPressUpdateNames {
		return false
	}
	for _, names := range [][]string{in.Plugins, in.Themes} {
		seen := map[string]bool{}
		for _, name := range names {
			if !wpSlugPattern.MatchString(name) || seen[name] {
				return false
			}
			seen[name] = true
		}
	}
	return true
}

// wordPressUpdateSteps is the update, in order: core and its database
// first, as WordPress's own Updates screen does, then the plugins and
// themes named, then the version now installed. --skip-plugins and
// --skip-themes keep the tenant's plugin and theme code from loading, as in
// the check, so a broken plugin cannot stop its own update. --include-vcs
// updates a plugin or theme that is a Git checkout too, as the Updates
// screen does: without it WP-CLI 3 leaves it as it is, although the admin
// chose it by name.
func wordPressUpdateSteps(in UpdateWordPressInput) []wordPressCheckStep {
	with := func(args ...string) []string { return append(args, "--skip-plugins", "--skip-themes") }
	steps := []wordPressCheckStep{{"installed", with("core", "is-installed")}}
	if in.Core {
		steps = append(steps, wordPressCheckStep{"core", with("core", "update")}, wordPressCheckStep{"database", with("core", "update-db")})
	}
	if len(in.Plugins) > 0 {
		steps = append(steps, wordPressCheckStep{"plugins", with(append(append([]string{"plugin", "update"}, in.Plugins...), "--include-vcs")...)})
	}
	if len(in.Themes) > 0 {
		steps = append(steps, wordPressCheckStep{"themes", with(append(append([]string{"theme", "update"}, in.Themes...), "--include-vcs")...)})
	}
	return append(steps, wordPressCheckStep{"version", with("core", "version")})
}

// runWordPressUpdate runs the update's steps in order with run, as
// readWordPressUpdates does, and stops at the first that fails. A writing
// step that could not finish (stopped at the limit, or its unit not
// stopped cleanly) may be half done, so it is reported by name like a
// failed one, never as an update that did not start. Once every part is
// updated, a version that cannot be read leaves the result's version empty
// instead of failing the update.
func runWordPressUpdate(in UpdateWordPressInput, run func(wordPressCheckStep) (stdout []byte, code int, stderr []byte, err error)) (UpdateWordPressResult, error) {
	for _, st := range wordPressUpdateSteps(in) {
		stdout, code, stderr, err := run(st)
		switch {
		case st.name == "version":
			version := string(bytes.TrimSpace(stdout))
			if err != nil || code != 0 || !wpVersionPattern.MatchString(version) {
				return UpdateWordPressResult{}, nil
			}
			return UpdateWordPressResult{Version: version}, nil
		case err != nil && st.name == "installed":
			return UpdateWordPressResult{}, err
		case err != nil:
			return UpdateWordPressResult{}, &WordPressUpdateError{Step: st.name, Detail: "WP-CLI was stopped before it finished, so this step may be half done"}
		case code != 0 && st.name == "installed":
			return UpdateWordPressResult{}, ErrNotWordPress
		case code != 0:
			return UpdateWordPressResult{}, &WordPressUpdateError{Step: st.name, Detail: installDetail(stderr)}
		}
	}
	return UpdateWordPressResult{}, nil
}

// validWordPressUpdateStep is the client's check of a failure's step.
func validWordPressUpdateStep(step string) bool {
	for _, name := range wordPressUpdateFailedSteps {
		if step == name {
			return true
		}
	}
	return false
}
