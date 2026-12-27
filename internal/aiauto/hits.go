package aiauto

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A website's log is written by strangers: a program that logs what a
// visitor sent, line break and all, puts any line there, PHP's own among
// them. So nothing here is proof. These rules only decide whether the panel
// goes on; what it may then do is bounded whoever wrote the line.

// Limits are the PHP limits that may be raised, those PHP names in its log
// when a request runs into them. upload_max_filesize is not one: PHP tells the
// website's program about a file that is too large and logs nothing.
var Limits = []string{"memory_limit", "post_max_size", "max_execution_time", "max_input_time", "max_input_vars"}

// Hit is one log line in which PHP says a request ran into a limit.
type Hit struct{ Setting, Line string }

// PHP's own words, each with the limit that was in force. PHP says "Maximum
// execution time" for max_input_time too, with that limit's number.
var (
	memoryHit = regexp.MustCompile(`^PHP Fatal error: +Allowed memory size of ([0-9]{1,15}) bytes exhausted`)
	timeHit   = regexp.MustCompile(`^PHP Fatal error: +Maximum execution time of ([0-9]{1,6}) seconds? exceeded`)
	varsHit   = regexp.MustCompile(`^PHP Warning: +(?:PHP Request Startup|Unknown): Input variables exceeded ([0-9]{1,9})\.`)
	postHit   = regexp.MustCompile(`^PHP Warning: +(?:(?:PHP Request Startup|Unknown): )?POST Content-Length of [0-9]{1,19} bytes exceeds the limit of ([0-9]{1,15}) bytes`)
)

// Hits are the lines that say PHP hit a limit the website still has. now is
// each limit's value; one that is missing is not known and never hit. A line
// with another number is about a limit from before a change, or one the
// website's own code set, which raising the website's would not cure.
func Hits(lines []string, now map[string]string) []Hit {
	out := []Hit{}
	for _, line := range lines {
		// What PHP wrote starts after the web server's own prefix. Words
		// further on in a line are somebody's text about an error.
		said := line
		if _, after, ok := strings.Cut(line, "[STDERR]"); ok {
			said = after
		}
		said = strings.TrimLeft(said, " ")
		for _, form := range []struct {
			pattern  *regexp.Regexp
			settings []string
		}{
			{memoryHit, []string{"memory_limit"}},
			{timeHit, []string{"max_execution_time", "max_input_time"}},
			{varsHit, []string{"max_input_vars"}},
			{postHit, []string{"post_max_size"}},
		} {
			m := form.pattern.FindStringSubmatch(said)
			if m == nil {
				continue
			}
			i := slices.IndexFunc(form.settings, func(name string) bool { return amount(now[name]) == m[1] })
			if i >= 0 {
				out = append(out, Hit{form.settings[i], line})
			}
			break
		}
	}
	return out
}

// Said is what PHP logs when a request runs into setting at value, in PHP's
// words and with nothing a visitor could have written.
func Said(setting, value string) string {
	n := amount(value)
	switch setting {
	case "memory_limit":
		return "Allowed memory size of " + n + " bytes exhausted"
	case "post_max_size":
		return "POST Content-Length exceeds the limit of " + n + " bytes"
	case "max_execution_time", "max_input_time":
		unit := " seconds"
		if n == "1" {
			unit = " second"
		}
		return "Maximum execution time of " + n + unit + " exceeded"
	case "max_input_vars":
		return "Input variables exceeded " + n
	}
	return ""
}

var setValue = regexp.MustCompile(`^([1-9][0-9]{0,9})([KMGkmg]?)$`)

// amount is a value as PHP's messages give it: a size in bytes, else the
// number itself. "" for anything else, no limit (-1, 0) among it.
func amount(value string) string {
	m := setValue.FindStringSubmatch(value)
	if m == nil {
		return ""
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	switch strings.ToUpper(m[2]) {
	case "K":
		n <<= 10
	case "M":
		n <<= 20
	case "G":
		n <<= 30
	}
	return strconv.FormatInt(n, 10)
}

// maxSeen is how many lines of a log are remembered: more than one look can
// read (hostaccounts.MaxLogTailLines, 200).
const maxSeen = 256

// fresh is the lines of a log's end that were not there when it was last read,
// and what is then remembered. The web server only adds to a log, so what was
// read before is what the end now begins with: the longest such stretch is
// old, and all after it is new, a line that repeats an older one word for word
// too. When there is no such stretch the log is another one, a new one after a
// rotation or an older one put back, and only a line that was never seen is
// new. An empty or missing log forgets nothing.
func fresh(lines, seen []string) (after, remembered []string) {
	digests := make([]string, len(lines))
	for i, line := range lines {
		digests[i] = digest(line)
	}
	for n := min(len(seen), len(digests)); n > 0; n-- {
		if slices.Equal(seen[len(seen)-n:], digests[:n]) {
			return lines[n:], last(slices.Concat(seen, digests[n:]))
		}
	}
	known := make(map[string]bool, len(seen))
	for _, d := range seen {
		known[d] = true
	}
	for i, line := range lines {
		if !known[digests[i]] {
			after = append(after, line)
		}
	}
	if len(after) == 0 {
		return nil, seen
	}
	return after, last(slices.Concat(seen, digests))
}

func last(digests []string) []string { return digests[max(len(digests)-maxSeen, 0):] }

// digest names a line without keeping its words.
func digest(line string) string {
	sum := sha256.Sum256([]byte(line))
	return hex.EncodeToString(sum[:8])
}
