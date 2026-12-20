package hostaccounts

import (
	"bytes"
	"context"
)

// UpdateWordPressInput asks to update parts of an account's live WordPress
// site: its core (with the database upgrade that follows) and the plugins
// and themes named, by their folder names. The revision is the one the
// caller saw, as for the install and the check.
type UpdateWordPressInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	Core             bool     `json:"core"`
	Plugins          []string `json:"plugins"`
	Themes           []string `json:"themes"`
}

// UpdateWordPressResult is the core version installed after the update.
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

// wordPressUpdateStepNames is every step an update may report, in order.
var wordPressUpdateStepNames = []string{"installed", "core", "database", "plugins", "themes", "version"}

// validUpdateWordPress checks that an update names something to update and
// only wordpress.org folder names, each once. A name cannot start with a
// dash, so WP-CLI never reads one as an option.
func validUpdateWordPress(in UpdateWordPressInput) bool {
	if !in.Core && len(in.Plugins) == 0 && len(in.Themes) == 0 {
		return false
	}
	for _, names := range [][]string{in.Plugins, in.Themes} {
		if len(names) > maxWordPressListItems {
			return false
		}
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
// the check, so a broken plugin cannot stop its own update.
func wordPressUpdateSteps(in UpdateWordPressInput) []wordPressCheckStep {
	with := func(args ...string) []string { return append(args, "--skip-plugins", "--skip-themes") }
	steps := []wordPressCheckStep{{"installed", with("core", "is-installed")}}
	if in.Core {
		steps = append(steps, wordPressCheckStep{"core", with("core", "update")}, wordPressCheckStep{"database", with("core", "update-db")})
	}
	if len(in.Plugins) > 0 {
		steps = append(steps, wordPressCheckStep{"plugins", with(append([]string{"plugin", "update"}, in.Plugins...)...)})
	}
	if len(in.Themes) > 0 {
		steps = append(steps, wordPressCheckStep{"themes", with(append([]string{"theme", "update"}, in.Themes...)...)})
	}
	return append(steps, wordPressCheckStep{"version", with("core", "version")})
}

// runWordPressUpdate runs the update's steps in order with run, as
// readWordPressUpdates does, and stops at the first that fails.
func runWordPressUpdate(in UpdateWordPressInput, run func(wordPressCheckStep) (stdout []byte, code int, stderr []byte, err error)) (UpdateWordPressResult, error) {
	var out UpdateWordPressResult
	for _, st := range wordPressUpdateSteps(in) {
		stdout, code, stderr, err := run(st)
		if err != nil {
			return UpdateWordPressResult{}, err
		}
		if code != 0 {
			if st.name == "installed" {
				return UpdateWordPressResult{}, ErrNotWordPress
			}
			return UpdateWordPressResult{}, &WordPressUpdateError{Step: st.name, Detail: installDetail(stderr)}
		}
		if st.name == "version" {
			out.Version = string(bytes.TrimSpace(stdout))
			if !wpVersionPattern.MatchString(out.Version) {
				return UpdateWordPressResult{}, &WordPressUpdateError{Step: st.name, Detail: "WP-CLI did not print a WordPress version"}
			}
		}
	}
	return out, nil
}

// validWordPressUpdateStep is the client's check of a failure's step.
func validWordPressUpdateStep(step string) bool {
	for _, name := range wordPressUpdateStepNames {
		if step == name {
			return true
		}
	}
	return false
}
