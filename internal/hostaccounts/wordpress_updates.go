package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

// ErrNotWordPress means the account's live site has no WordPress install
// that WP-CLI can read: there is nothing to check.
var ErrNotWordPress = errors.New("the website has no WordPress install")

// WordPressCheckError says a WP-CLI step of the update check failed, with
// the end of what it wrote to its error stream (installDetail's form).
type WordPressCheckError struct {
	Detail string `json:"detail"`
}

func (e *WordPressCheckError) Error() string { return "the WordPress update check failed" }

// WordPressUpdatesInput asks for the update check of an account's live
// site. The revision is the one the caller saw, as for the install.
type WordPressUpdatesInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
}

// WordPressUpdate is one part of a WordPress site with a newer version.
// Name is the plugin's or theme's folder name, or "wordpress" for core.
type WordPressUpdate struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	UpdateVersion string `json:"update_version"`
}

// WordPressUpdates is what the check found: the installed core version and
// every part with a newer version on wordpress.org. Each list is empty, not
// missing, when nothing is due.
type WordPressUpdates struct {
	Version string            `json:"version"`
	Core    []WordPressUpdate `json:"core"`
	Plugins []WordPressUpdate `json:"plugins"`
	Themes  []WordPressUpdate `json:"themes"`
}

// WordPressUpdatesService is implemented by the store and the client.
type WordPressUpdatesService interface {
	WordPressUpdates(ctx context.Context, id string, in WordPressUpdatesInput, actor string) (WordPressUpdates, error)
}

// wordpressUpdatesTimeout bounds the whole check: five WP-CLI runs, three of
// which ask wordpress.org.
const wordpressUpdatesTimeout = 3 * time.Minute

// maxWordPressListOutput bounds what one list step may print on stdout. A
// site with hundreds of plugins prints well under this; more is refused.
const maxWordPressListOutput = 256 << 10

// maxWordPressListItems bounds the entries one list may hold.
const maxWordPressListItems = 500

// wpSlugPattern is a plugin or theme folder name as wordpress.org names
// them. Anything else in the list is dropped: the output comes from a
// program the tenant's own files can change.
var wpSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)

// wordPressCheckStep is one WP-CLI run of the check: its arguments after
// the PHP options, and whether its stdout is a JSON list to read.
type wordPressCheckStep struct {
	name string
	args []string
}

// wordPressCheckSteps is the whole check, in order. --skip-plugins and
// --skip-themes keep the tenant's plugin and theme code from loading, so
// a broken plugin cannot break the check; WordPress still reads their
// headers and asks wordpress.org for their updates.
func wordPressCheckSteps() []wordPressCheckStep {
	skip := []string{"--skip-plugins", "--skip-themes"}
	list := func(args ...string) []string { return append(append(args, skip...), "--format=json") }
	return []wordPressCheckStep{
		{"installed", append([]string{"core", "is-installed"}, skip...)},
		{"version", append([]string{"core", "version"}, skip...)},
		{"core", list("core", "check-update", "--fields=version")},
		{"plugins", list("plugin", "list", "--update=available", "--fields=name,version,update_version")},
		{"themes", list("theme", "list", "--update=available", "--fields=name,version,update_version")},
	}
}

// readWordPressUpdates runs the check's steps in order with run, which
// returns the step's stdout, its exit status, and the end of its stderr.
// The first step's non-zero status means WordPress is not installed.
func readWordPressUpdates(run func(wordPressCheckStep) (stdout []byte, code int, stderr []byte, err error)) (WordPressUpdates, error) {
	var out WordPressUpdates
	for _, st := range wordPressCheckSteps() {
		stdout, code, stderr, err := run(st)
		if err != nil {
			return WordPressUpdates{}, err
		}
		if code != 0 {
			if st.name == "installed" {
				return WordPressUpdates{}, ErrNotWordPress
			}
			return WordPressUpdates{}, &WordPressCheckError{Detail: installDetail(stderr)}
		}
		switch st.name {
		case "version":
			out.Version = string(bytes.TrimSpace(stdout))
			if !wpVersionPattern.MatchString(out.Version) {
				return WordPressUpdates{}, &WordPressCheckError{Detail: "WP-CLI did not print a WordPress version"}
			}
		case "core":
			versions, ok := parseCoreUpdates(stdout, out.Version)
			if !ok {
				return WordPressUpdates{}, &WordPressCheckError{Detail: "WP-CLI's core update list was not one this check reads"}
			}
			out.Core = versions
		case "plugins", "themes":
			items, ok := parseWordPressList(stdout)
			if !ok {
				return WordPressUpdates{}, &WordPressCheckError{Detail: "WP-CLI's " + st.name + " list was not one this check reads"}
			}
			if st.name == "plugins" {
				out.Plugins = items
			} else {
				out.Themes = items
			}
		}
	}
	return out, nil
}

// parseCoreUpdates reads `wp core check-update --fields=version
// --format=json`: a JSON list of objects with a version. WP-CLI 2.12.0
// prints "[]" when nothing is due; empty output after a zero exit status
// means the same. Versions that are not WordPress versions, or that are the
// installed one (a language pack's reinstall), are dropped.
func parseCoreUpdates(stdout []byte, installed string) ([]WordPressUpdate, bool) {
	if len(bytes.TrimSpace(stdout)) == 0 {
		return []WordPressUpdate{}, true
	}
	var raw []struct {
		Version string `json:"version"`
	}
	if !decodeWordPressList(stdout, &raw) {
		return nil, false
	}
	out := []WordPressUpdate{}
	for _, item := range raw {
		if wpVersionPattern.MatchString(item.Version) && item.Version != installed {
			out = append(out, WordPressUpdate{Name: "wordpress", Version: installed, UpdateVersion: item.Version})
		}
	}
	return out, true
}

// parseWordPressList reads a plugin or theme list with name, version and
// update_version. An entry whose name or versions are not ones this check
// trusts is dropped, as is one with no newer version.
func parseWordPressList(stdout []byte) ([]WordPressUpdate, bool) {
	var raw []WordPressUpdate
	if !decodeWordPressList(stdout, &raw) {
		return nil, false
	}
	out := []WordPressUpdate{}
	for _, item := range raw {
		if wpSlugPattern.MatchString(item.Name) && wpVersionPattern.MatchString(item.Version) && wpVersionPattern.MatchString(item.UpdateVersion) && item.Version != item.UpdateVersion {
			out = append(out, item)
		}
	}
	return out, true
}

// decodeWordPressList decodes one JSON list, bounded in size and length,
// with nothing after it.
func decodeWordPressList(stdout []byte, into any) bool {
	stdout = bytes.TrimSpace(stdout)
	if len(stdout) == 0 || len(stdout) > maxWordPressListOutput || stdout[0] != '[' {
		return false
	}
	var items []json.RawMessage
	if json.Unmarshal(stdout, &items) != nil || len(items) > maxWordPressListItems {
		return false
	}
	return json.Unmarshal(stdout, into) == nil
}

// validWordPressUpdates checks an answer the way the broker built it: a
// version, three lists that are present and bounded, and every entry one
// the parsers keep.
func validWordPressUpdates(u WordPressUpdates) bool {
	if !wpVersionPattern.MatchString(u.Version) || u.Core == nil || u.Plugins == nil || u.Themes == nil {
		return false
	}
	for _, list := range [][]WordPressUpdate{u.Core, u.Plugins, u.Themes} {
		if len(list) > maxWordPressListItems {
			return false
		}
		for _, item := range list {
			if !wpSlugPattern.MatchString(item.Name) || !wpVersionPattern.MatchString(item.Version) || !wpVersionPattern.MatchString(item.UpdateVersion) || item.Version == item.UpdateVersion {
				return false
			}
		}
	}
	return true
}
