package aihelp

import (
	"reflect"
	"strings"
	"testing"
)

func TestSuggestions(t *testing.T) {
	const tag = "suggest-0123456789abcdef"
	memory := Suggestion{"memory_limit", "256M"}
	for name, c := range map[string]struct {
		lines []string
		want  []Suggestion
	}{
		"one":                 {[]string{tag + " memory_limit 256M"}, []Suggestion{memory}},
		"both kinds, CRLF":    {[]string{tag + " memory_limit 256M\r", tag + " php_version 8.4\r"}, []Suggestion{memory, {"php_version", "8.4"}}},
		"said twice":          {[]string{tag + " memory_limit 256M", tag + " memory_limit 256M"}, []Suggestion{memory}},
		"two disagree":        {[]string{tag + " memory_limit 256M", tag + " max_input_vars 2000", tag + " memory_limit 512M"}, []Suggestion{{"max_input_vars", "2000"}}},
		"two versions":        {[]string{tag + " php_version 8.3", tag + " php_version 8.4"}, []Suggestion{}},
		"unknown setting":     {[]string{tag + " display_errors 1", tag + " disable_functions 0", tag + " MEMORY_LIMIT 256M"}, []Suggestion{}},
		"no tag":              {[]string{"memory_limit 256M", "SUGGEST memory_limit 256M", "suggest-ffffffffffffffff memory_limit 256M"}, []Suggestion{}},
		"not the whole line":  {[]string{" " + tag + " memory_limit 256M", "> " + tag + " memory_limit 256M", "`" + tag + " memory_limit 256M`", tag + " memory_limit 256M ", tag + "  memory_limit 256M", tag + " memory_limit 256M; rm -rf /"}, []Suggestion{}},
		"another value shape": {[]string{tag + " memory_limit -1", tag + " memory_limit 256m", tag + " memory_limit 256MB", tag + " max_execution_time 0", tag + " max_execution_time 1e9", tag + " php_version 8.3/../x", tag + " upload_max_filesize /etc/passwd"}, []Suggestion{}},
		"markup":              {[]string{tag + " memory_limit <b>256M</b>", "<" + tag + " memory_limit 256M>"}, []Suggestion{}},
		"hidden characters":   {[]string{tag + " memory_limit 2\u200b56M", tag + " memory_limit \u202e652M", "\u200f" + tag + " memory_limit 256M", tag + " memory\u00ad_limit 256M", tag + " memory_limit 256M\u2069", tag + " memory_limit ٢٥٦M", tag + " memory_limit ２５６M"}, []Suggestion{}},
		"a very long line":    {[]string{tag + " memory_limit " + strings.Repeat("9", 5000) + "M"}, []Suggestion{}},
	} {
		a, err := answer("Why it fails.\n\n"+strings.Join(c.lines, "\n"), false)
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Suggestions(tag); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}

	ten := []string{}
	for range 10 {
		ten = append(ten, tag+" memory_limit 256M")
	}
	a, _ := answer("Why.\n"+strings.Join(ten, "\n")+"\nAnd "+tag+" was the form.\nAfter.", false)
	if got := a.Suggestions(tag); len(got) != 1 || a.Shown(tag) != "Why.\nAfter." {
		t.Fatalf("%v %q", got, a.Shown(tag))
	}
	// Cut short, a value may be half of one.
	cut, _ := answer("Why.\n"+tag+" max_execution_time 12", true)
	if got := cut.Suggestions(tag); got != nil || cut.Shown(tag) != "Why." {
		t.Fatalf("%v %q", got, cut.Shown(tag))
	}
	long, _ := answer(strings.Repeat("a", maxAnswerBytes)+"\n"+tag+" memory_limit 256M", false)
	if got := long.Suggestions(tag); got != nil || !long.Cut {
		t.Fatalf("%v %v", got, long.Cut)
	}
}
