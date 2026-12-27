package aihelp

import (
	"regexp"
	"slices"
	"strings"
)

// A model may end its answer with lines that propose a change: a tag the
// request named, a setting, a value. A log is written by strangers, so the
// answer is hostile text: a line is read only in this one form, with a name
// from this list and a value of that name's shape, or it is not read at all.
// Nothing is repaired. What may then be offered to a person is the panel's to
// check against the website (internal/api).

// PHPVersionSetting is the name a suggested PHP version goes by.
const PHPVersionSetting = "php_version"

// SuggestedLimits are the PHP limits a model may suggest raising: none of
// them can weaken what PHP forbids a website. A setting the panel learns to
// change is not suggested until it is added here.
var SuggestedLimits = []string{"memory_limit", "max_execution_time", "max_input_time", "upload_max_filesize", "post_max_size", "max_input_vars"}

// Suggestion is one line in the form.
type Suggestion struct{ Name, Value string }

var suggestionValues = map[string]*regexp.Regexp{
	"memory_limit":        suggestedSize,
	"upload_max_filesize": suggestedSize,
	"post_max_size":       suggestedSize,
	"max_execution_time":  suggestedNumber,
	"max_input_time":      suggestedNumber,
	"max_input_vars":      suggestedNumber,
	PHPVersionSetting:     regexp.MustCompile(`^[1-9]\.[0-9]$`),
}

var (
	suggestedSize   = regexp.MustCompile(`^[1-9][0-9]{0,4}[KMG]$`)
	suggestedNumber = regexp.MustCompile(`^[1-9][0-9]{0,5}$`)
)

// Suggestions reads the answer as the service sent it: each line that is the
// tag, one space, a name, one space and a value, and nothing else. A name
// given two different values is left out altogether; the same line twice
// counts once. An answer that was cut short gives none, since a value may be
// cut in half.
func (a Answer) Suggestions(tag string) []Suggestion {
	if a.Cut || tag == "" {
		return nil
	}
	found := []Suggestion{}
	disagree := map[string]bool{}
	for line := range strings.SplitSeq(a.raw, "\n") {
		rest, tagged := strings.CutPrefix(strings.TrimSuffix(line, "\r"), tag+" ")
		if !tagged {
			continue
		}
		name, value, _ := strings.Cut(rest, " ")
		if form := suggestionValues[name]; form == nil || !form.MatchString(value) {
			continue
		}
		at := slices.IndexFunc(found, func(s Suggestion) bool { return s.Name == name })
		switch {
		case at < 0:
			found = append(found, Suggestion{name, value})
		case found[at].Value != value:
			disagree[name] = true
		}
	}
	return slices.DeleteFunc(found, func(s Suggestion) bool { return disagree[s.Name] })
}

// Shown is the answer's text without any line that holds the tag, so a person
// reads the explanation and none of the form.
func (a Answer) Shown(tag string) string {
	if tag == "" {
		return a.Text
	}
	lines := slices.DeleteFunc(strings.Split(a.Text, "\n"), func(line string) bool { return strings.Contains(line, tag) })
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
