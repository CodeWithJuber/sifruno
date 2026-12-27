package api

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"sifruno/internal/aihelp"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/plans"
)

// What AI help may suggest changing: a website's PHP limits, upwards only,
// and its PHP version. A suggestion is checked against the website as it is
// when the answer comes, and is offered or dropped, never altered. The change
// itself is the website's own php-settings or php route, asked by the admin's
// browser with the revision checked here; those routes check it again. On a
// website where an admin let AI help raise limits by itself, the panel makes
// it (ai_help_auto.go). This file only reads.

// AIHelpSuggestion is one change a person may make.
type AIHelpSuggestion struct {
	Setting  string                   `json:"setting" enum:"memory_limit,max_execution_time,max_input_time,upload_max_filesize,post_max_size,max_input_vars,php_version"`
	From     string                   `json:"from" doc:"What the website runs with now."`
	To       string                   `json:"to"`
	Revision uint64                   `json:"revision" doc:"The hosting account's revision this was checked against: the change sends it as expected_revision, so a website that changed since is refused (409)."`
	Settings []WebsitePHPSettingInput `json:"settings,omitempty" doc:"For a PHP limit: the whole set the php-settings route takes, which is what was set on the website's page with this one value changed."`
}

const aiHelpMostSuggestions = 3

// phpSupportEnds is the last day PHP fixes security problems in each version
// (php.net/supported-versions.php, read 2026-12-27). A version that is not
// listed counts as out of support.
var phpSupportEnds = map[string]string{
	"7.4": "2022-11-28", "8.0": "2023-11-26", "8.1": "2025-12-31",
	"8.2": "2026-12-31", "8.3": "2027-12-31", "8.4": "2028-12-31",
}

func phpOutOfSupport(version string, now time.Time) bool {
	return now.UTC().Format(time.DateOnly) > phpSupportEnds[version]
}

// phpBuiltIn is PHP's own value of each limit a php.ini does not name.
var phpBuiltIn = map[string]string{
	"memory_limit": "128M", "upload_max_filesize": "2M", "post_max_size": "8M",
	"max_execution_time": "30", "max_input_time": "-1", "max_input_vars": "1000",
}

// phpDefaults is what a website with no setting of its own gets from a
// version's php.ini files: the server's, which websites cannot change. Nil
// when the main file cannot be read, so nothing is then taken to be known.
func phpDefaults(version string) map[string]string {
	etc := filepath.Join(phpRoot, "lsphp"+strings.ReplaceAll(version, ".", ""), "etc")
	main := filepath.Join(etc, "php-litespeed.ini") // PHP reads this one instead, when it is there
	if _, err := os.Stat(main); err != nil {
		main = filepath.Join(etc, "php.ini")
	}
	extra, _ := filepath.Glob(filepath.Join(etc, "php.d", "*.ini")) // sorted, as PHP reads them
	out := map[string]string{}
	for name, value := range phpBuiltIn {
		out[name] = value
	}
	for i, path := range append([]string{main}, extra...) {
		file, err := os.Open(path)
		if err != nil {
			if i == 0 {
				return nil
			}
			continue
		}
		lines := bufio.NewScanner(io.LimitReader(file, 1<<20))
		for lines.Scan() {
			line := strings.TrimSpace(lines.Text())
			if strings.HasPrefix(line, "[PATH=") || strings.HasPrefix(line, "[HOST=") {
				break // for one folder or host only
			}
			name, value, ok := strings.Cut(line, "=")
			if _, known := phpBuiltIn[strings.TrimSpace(name)]; !ok || !known {
				continue
			}
			value, _, _ = strings.Cut(value, ";")
			out[strings.TrimSpace(name)] = strings.ToUpper(strings.Trim(strings.TrimSpace(value), `"`))
		}
		err = lines.Err()
		file.Close()
		if err != nil {
			return nil
		}
	}
	return out
}

// aiHelpNow is what a website runs with, as far as it can be known.
type aiHelpNow struct {
	// current holds each limit's value; a name that is missing is unknown.
	current map[string]string
	// versions are the other PHP versions the website could use.
	versions []string
	// panel is what was set on the website's page, and memoryMiB its memory:
	// both only when current was read.
	panel     []hostaccounts.PHPSettingInput
	memoryMiB int
}

func aiHelpWebsiteNow(ctx context.Context, o Options, site Website, account hostaccounts.Account) aiHelpNow {
	now := aiHelpNow{current: map[string]string{}, versions: aiHelpVersions(site, account, time.Now())}
	service, ok := o.Accounts.(hostaccounts.PHPSettingsService)
	if !ok {
		return now
	}
	view, err := service.PHPSettings(ctx, account.ID)
	if err != nil || view.Revision != account.Revision {
		return now
	}
	return now.with(account, view)
}

// with adds what the account service says of the website's PHP settings.
func (now aiHelpNow) with(account hostaccounts.Account, view hostaccounts.PHPSettingsView) aiHelpNow {
	now.memoryMiB = view.MemoryMiB
	defaults := phpDefaults(account.Web.PHPVersion)
	inEffect := view.InEffect()
	for _, name := range aihelp.SuggestedLimits {
		value := defaults[name]
		if i := slices.IndexFunc(inEffect, func(s hostaccounts.PHPSettingInEffect) bool { return s.Name == name }); i >= 0 {
			value = inEffect[i].Value
			if inEffect[i].Source == "panel" {
				now.panel = append(now.panel, hostaccounts.PHPSettingInput{Name: name, Value: value})
			}
		}
		// Only a value that can be compared: not "no limit" (-1, 0) or any
		// other form.
		if value != "" && !hostaccounts.PHPSettingOver(name, value, value) {
			now.current[name] = value
		}
	}
	return now
}

// aiHelpVersions are the installed versions the website could change to now:
// for an app website only those the app lists, and none that is out of
// support while the current one is not.
func aiHelpVersions(site Website, account hostaccounts.Account, at time.Time) []string {
	out := []string{}
	current := account.Web.PHPVersion
	if !slices.Contains(websitePHP, current) {
		return out
	}
	var app hostaccounts.App
	if site.Kind == "app" {
		if site.App == nil {
			return out
		}
		app, _ = hostaccounts.AppByID(site.App.ID) // an unknown app lists no version
	}
	for _, v := range installedPHP() {
		if v == current || site.Kind == "app" && !slices.Contains(app.PHP, v) || phpOutOfSupport(v, at) && !phpOutOfSupport(current, at) {
			continue
		}
		out = append(out, v)
	}
	return out
}

// aiHelpSuggest is what of the model's suggestions the website could take as
// it is now, at most three. It reads the website again, after the answer.
func aiHelpSuggest(ctx context.Context, o Options, accountID string, suggested []aihelp.Suggestion) []AIHelpSuggestion {
	out := []AIHelpSuggestion{}
	if len(suggested) == 0 {
		return out
	}
	site, account, err := findWebsite(ctx, o, accountID)
	if err != nil || site.State == partlyDeleted || account.State != "active" {
		return out
	}
	now := aiHelpWebsiteNow(ctx, o, site, account)
	for _, s := range suggested {
		if len(out) == aiHelpMostSuggestions {
			break
		}
		if s.Name == aihelp.PHPVersionSetting {
			// The route refuses a website with no disk quota; the page holds
			// the version back while the website's folder is changed.
			if slices.Contains(now.versions, s.Value) && !account.SiteFolderChanged && account.Web.QuotaMiB != 0 {
				out = append(out, AIHelpSuggestion{Setting: s.Name, From: account.Web.PHPVersion, To: s.Value, Revision: account.Revision})
			}
			continue
		}
		from := now.current[s.Name]
		if !slices.Contains(aihelp.SuggestedLimits, s.Name) || from == "" || !hostaccounts.PHPSettingOver(s.Name, s.Value, from) || !aiHelpAllowed(o, account, s) {
			continue
		}
		// An upload is sent inside a form post: a larger one than the post
		// may be changes nothing.
		if post := now.current["post_max_size"]; s.Name == "upload_max_filesize" && post != "" && hostaccounts.PHPSettingOver("post_max_size", s.Value, post) {
			continue
		}
		set := slices.DeleteFunc(slices.Clone(now.panel), func(p hostaccounts.PHPSettingInput) bool { return p.Name == s.Name })
		set = append(set, hostaccounts.PHPSettingInput{Name: s.Name, Value: s.Value})
		// The same check the route makes of the whole set.
		if len(hostaccounts.CheckPHPSettingsInput(set, now.memoryMiB)) > 0 {
			continue
		}
		settings := make([]WebsitePHPSettingInput, len(set))
		for i, p := range set {
			settings[i] = WebsitePHPSettingInput{Name: p.Name, Value: p.Value}
		}
		out = append(out, AIHelpSuggestion{Setting: s.Name, From: from, To: s.Value, Revision: account.Revision, Settings: settings})
	}
	return out
}

// aiHelpAllowed holds a suggested limit to the server's PHP limits (the
// highest values saved under Settings) and memory_limit to the website's
// plan. The routes do not hold an admin to either; a suggestion is held to
// both. What cannot be read allows nothing.
func aiHelpAllowed(o Options, account hostaccounts.Account, s aihelp.Suggestion) bool {
	if o.PHPLimits != nil {
		saved, err := o.PHPLimits.Read()
		if err != nil {
			return false
		}
		if highest := saved.Limits[s.Name]; highest != "" && hostaccounts.PHPSettingOver(s.Name, s.Value, highest) {
			return false
		}
	}
	if s.Name != "memory_limit" {
		return true
	}
	list, unread := savedPlans(o)
	if unread {
		return account.Plan == "" || account.Plan == "default"
	}
	p, onPlan := plans.Named(list, account.Plan)
	return !onPlan || !hostaccounts.PHPSettingOver(s.Name, s.Value, hostaccounts.MemoryLimitMax(p.Limits.MemoryMiB))
}
