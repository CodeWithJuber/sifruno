// Package updates says which Sifruno release is the latest one published,
// for the panel's Updates page. The panel asks GitHub's API from the
// server, with a short timeout and a size limit, and keeps the answer for a
// few minutes: GitHub allows an address 60 unauthenticated requests an
// hour, and every admin who opens the page would otherwise spend one.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sifruno/internal/version"
)

const (
	// GitHubLatest is GitHub's answer about the newest published release
	// (drafts and pre-releases are never "latest").
	GitHubLatest = "https://api.github.com/repos/CodeWithJuber/sifruno/releases/latest"
	// ReleasesPage lists every release; a release's notes are under it.
	ReleasesPage = "https://github.com/CodeWithJuber/sifruno/releases"

	fetchTimeout = 10 * time.Second
	maxAnswer    = 1 << 20
	// keepFound is how long an answer is kept: a release, or none yet.
	keepFound = 5 * time.Minute
	// keepProblem is how long a failure is kept, so a page reloaded in a
	// loop does not ask GitHub each time.
	keepProblem = time.Minute
	// minRefresh is the shortest time between two questions to GitHub when
	// an admin presses Check again.
	minRefresh = 30 * time.Second
	userAgent  = "sifruno-panel"
)

// The states of an answer.
const (
	// Found: GitHub named the latest release.
	Found = "found"
	// None: GitHub answered 404, which for this API means the repository
	// has no published release yet.
	None = "none"
	// Unreachable: no answer came (DNS, network, TLS or the timeout).
	Unreachable = "unreachable"
	// Limited: GitHub refused for now (403 or 429), which without a token
	// is its hourly limit per address.
	Limited = "limited"
	// Unreadable: an answer came that is not a release the panel can read.
	Unreadable = "unreadable"
)

// Latest is what the panel knows about the latest release. Tag, Published
// and NotesURL are set when State is Found; Installable is true when the
// tag is one the update operation takes (vMAJOR.MINOR.PATCH). Detail is
// for "Technical details": the HTTP status or the error, never a secret.
type Latest struct {
	State       string    `json:"state"`
	Tag         string    `json:"tag,omitempty"`
	Published   time.Time `json:"published_at,omitzero"`
	NotesURL    string    `json:"notes_url,omitempty"`
	Installable bool      `json:"installable"`
	CheckedAt   time.Time `json:"checked_at"`
	Detail      string    `json:"detail,omitempty"`
}

// Feed asks one address for the latest release and keeps the answer.
type Feed struct {
	url    string
	client *http.Client
	now    func() time.Time

	mu     sync.Mutex // held while asking, so one question runs at a time
	last   Latest
	asked  time.Time
	keepTo time.Time

	// known is the last answer that named a release. It has no lock, so Kept
	// does not wait while GitHub is being asked.
	known atomic.Pointer[Latest]
}

// New makes a feed for url: GitHubLatest, or a test's stand-in. The
// client's own timeout is replaced by fetchTimeout; nil is a client with
// the environment's proxy settings and no redirects.
func New(url string, client *http.Client) *Feed {
	if client == nil {
		client = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: fetchTimeout}}
	} else {
		c := *client
		client = &c
	}
	client.Timeout = fetchTimeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Feed{url: url, client: client, now: time.Now}
}

// Latest answers from the kept answer while it is fresh, else asks. With
// refresh it asks again unless it asked less than minRefresh ago.
func (f *Feed) Latest(ctx context.Context, refresh bool) Latest {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	fresh := !f.asked.IsZero() && now.Before(f.keepTo)
	if fresh && (!refresh || now.Sub(f.asked) < minRefresh) {
		return f.last
	}
	f.last, f.asked = f.ask(ctx), now
	f.last.CheckedAt = now.UTC()
	if f.last.State == Found {
		known := f.last
		f.known.Store(&known)
	}
	keep := keepFound
	if f.last.State != Found && f.last.State != None {
		keep = keepProblem
	}
	f.keepTo = now.Add(keep)
	return f.last
}

// Kept is the last answer that named a release, whatever its age, and false
// when none came since the panel started. It never asks GitHub and never
// waits for a question that is running: CheckedAt says how old it is.
func (f *Feed) Kept() (Latest, bool) {
	if known := f.known.Load(); known != nil {
		return *known, true
	}
	return Latest{}, false
}

// release is the part of GitHub's release object the panel reads.
type release struct {
	TagName     string `json:"tag_name"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
}

func (f *Feed) ask(ctx context.Context) Latest {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, nil)
	if err != nil {
		return Latest{State: Unreadable, Detail: "the release address is not one the panel can ask"}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", userAgent)
	res, err := f.client.Do(req)
	if err != nil {
		return Latest{State: Unreachable, Detail: requestError(err)}
	}
	defer res.Body.Close()
	status := "HTTP " + strconv.Itoa(res.StatusCode)
	switch {
	case res.StatusCode == http.StatusNotFound:
		return Latest{State: None, Detail: status}
	case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests:
		if reset := res.Header.Get("X-RateLimit-Reset"); reset != "" {
			if at, e := strconv.ParseInt(reset, 10, 64); e == nil && at > 0 {
				status += ", the limit resets at " + time.Unix(at, 0).UTC().Format(time.RFC3339)
			}
		}
		return Latest{State: Limited, Detail: status}
	case res.StatusCode != http.StatusOK:
		return Latest{State: Unreadable, Detail: status}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err != nil {
		return Latest{State: Unreachable, Detail: "the answer was cut off: " + requestError(err)}
	}
	if len(body) > maxAnswer {
		return Latest{State: Unreadable, Detail: "the answer is larger than 1 MiB"}
	}
	var r release
	if json.Unmarshal(body, &r) != nil {
		return Latest{State: Unreadable, Detail: status + ", but not a release in JSON"}
	}
	return found(r)
}

// found checks GitHub's release: a tag of plain characters, a time, and
// notes on this repository's releases page (anything else is the page
// itself).
func found(r release) Latest {
	published, err := time.Parse(time.RFC3339, r.PublishedAt)
	if r.Draft || r.Prerelease || err != nil || !plainTag(r.TagName) {
		return Latest{State: Unreadable, Detail: "GitHub's latest release has no tag or date the panel can read"}
	}
	notes := ReleasesPage
	if strings.HasPrefix(r.HTMLURL, ReleasesPage+"/tag/") && plainTag(strings.TrimPrefix(r.HTMLURL, ReleasesPage+"/tag/")) {
		notes = r.HTMLURL
	}
	return Latest{State: Found, Tag: r.TagName, Published: published.UTC(), NotesURL: notes, Installable: version.IsRelease(r.TagName)}
}

// plainTag is a tag the page may show: what get.sh accepts as a tag.
func plainTag(tag string) bool {
	if tag == "" || len(tag) > 64 {
		return false
	}
	for i, c := range tag {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || i > 0 && (c == '.' || c == '_' || c == '-')
		if !ok {
			return false
		}
	}
	return true
}

// requestError is a failed request in a few words, without the address,
// which the page already names.
func requestError(err error) string {
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() || errors.Is(err, context.DeadlineExceeded) {
		return "no answer within " + fetchTimeout.String()
	}
	text := err.Error()
	if _, after, ok := strings.Cut(text, "\": "); ok {
		text = after
	}
	if len(text) > 300 {
		text = text[:300]
	}
	return text
}
