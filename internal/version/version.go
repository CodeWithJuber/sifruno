// Package version says which Sifruno this program is. A release build
// stamps the release tag into it (scripts/install/build-release.sh passes
// -ldflags "-X sifruno/internal/version.Tag=v1.2.3"); any other build says
// it is a development build, with the commit it came from when that is
// known, and never claims a release it is not.
package version

import (
	"regexp"
	"runtime/debug"
)

// Tag and Commit are set at build time with -ldflags -X. Tag is the
// release tag, only for a build of a release; Commit is the short commit
// a development build came from.
var (
	Tag    string
	Commit string
)

// releaseTag is the form of a Sifruno release tag: vMAJOR.MINOR.PATCH.
var releaseTag = regexp.MustCompile(`^v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}$`)

// commitPattern is what Commit may hold: a short commit, and "-dirty" when
// the tree had changes the commit does not hold.
var commitPattern = regexp.MustCompile(`^[0-9a-f]{7,40}(-dirty)?$`)

// Info is this program's version. Version is what a person reads: the
// release tag, "dev (<commit>)", or "unknown". Release is true only for a
// release tag; Commit is the commit of a development build, when known.
type Info struct {
	Version string `json:"version"`
	Release bool   `json:"release"`
	Commit  string `json:"commit,omitempty"`
}

// IsRelease reports whether tag is a Sifruno release tag.
func IsRelease(tag string) bool { return releaseTag.MatchString(tag) }

// Current is this program's version.
func Current() Info {
	if IsRelease(Tag) {
		return Info{Version: Tag, Release: true}
	}
	commit := Commit
	if !commitPattern.MatchString(commit) {
		commit = buildCommit()
	}
	if commit == "" {
		return Info{Version: "unknown"}
	}
	return Info{Version: "dev (" + commit + ")", Commit: commit}
}

// buildCommit is the commit Go recorded when it built this program from a
// Git checkout (go build without -buildvcs=false), shortened, or "".
func buildCommit() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var revision string
	modified := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if len(revision) < 7 {
		return ""
	}
	commit := revision[:7]
	if modified {
		commit += "-dirty"
	}
	if !commitPattern.MatchString(commit) {
		return ""
	}
	return commit
}

// Compare orders two release tags as numbers: -1 when a is older than b,
// 0 when they are the same release, 1 when a is newer. ok is false when
// either is not a release tag.
func Compare(a, b string) (order int, ok bool) {
	pa, oka := parts(a)
	pb, okb := parts(b)
	if !oka || !okb {
		return 0, false
	}
	for i := range pa {
		switch {
		case pa[i] < pb[i]:
			return -1, true
		case pa[i] > pb[i]:
			return 1, true
		}
	}
	return 0, true
}

func parts(tag string) ([3]int, bool) {
	var out [3]int
	if !IsRelease(tag) {
		return out, false
	}
	i := 0
	for _, c := range tag[1:] {
		if c == '.' {
			i++
			continue
		}
		out[i] = out[i]*10 + int(c-'0')
	}
	return out, true
}
