package updates

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const releaseJSON = `{"url":"https://api.github.com/repos/CodeWithJuber/sifruno/releases/1","tag_name":"v1.4.0","name":"Sifruno 1.4.0",
"html_url":"https://github.com/CodeWithJuber/sifruno/releases/tag/v1.4.0","draft":false,"prerelease":false,
"published_at":"2026-12-01T09:30:00Z","assets":[{"name":"sifruno-linux-amd64.tar.gz"}],"body":"What changed"}`

// stand is a stand-in for GitHub's API that answers status and body, and
// counts the questions.
func stand(t *testing.T, status int, body string, header map[string]string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.Header.Get("Accept") != "application/vnd.github+json" || r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" || r.Header.Get("User-Agent") != "sifruno-panel" || r.Header.Get("Authorization") != "" {
			t.Errorf("headers: %v", r.Header)
		}
		for k, v := range header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &asked
}

func TestLatestReadsGitHubsAnswers(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		header map[string]string
		want   Latest
		detail string
	}{
		{"a release", 200, releaseJSON, nil, Latest{State: Found, Tag: "v1.4.0", NotesURL: "https://github.com/CodeWithJuber/sifruno/releases/tag/v1.4.0", Installable: true}, ""},
		{"a tag the update does not take", 200, strings.Replace(releaseJSON, `"v1.4.0","name"`, `"v1.4.0-beta.1","name"`, 1), nil, Latest{State: Found, Tag: "v1.4.0-beta.1", NotesURL: "https://github.com/CodeWithJuber/sifruno/releases/tag/v1.4.0", Installable: false}, ""},
		{"notes elsewhere", 200, strings.Replace(releaseJSON, "https://github.com/CodeWithJuber/sifruno/releases/tag/v1.4.0", "https://evil.example/notes", 1), nil, Latest{State: Found, Tag: "v1.4.0", NotesURL: ReleasesPage, Installable: true}, ""},
		{"no release yet", 404, `{"message":"Not Found","documentation_url":"https://docs.github.com/rest/releases/releases#get-the-latest-release","status":"404"}`, nil, Latest{State: None}, "HTTP 404"},
		{"rate limited", 403, `{"message":"API rate limit exceeded"}`, map[string]string{"X-RateLimit-Reset": "1796000000"}, Latest{State: Limited}, "HTTP 403, the limit resets at 2026-11-30T"},
		{"too many requests", 429, ``, nil, Latest{State: Limited}, "HTTP 429"},
		{"a server error", 502, `<html>bad gateway</html>`, nil, Latest{State: Unreadable}, "HTTP 502"},
		{"not JSON", 200, `<html>a captive portal</html>`, nil, Latest{State: Unreadable}, "not a release in JSON"},
		{"no tag", 200, strings.Replace(releaseJSON, `"tag_name":"v1.4.0",`, ``, 1), nil, Latest{State: Unreadable}, "no tag or date"},
		{"a tag with a space", 200, strings.Replace(releaseJSON, `"v1.4.0","name"`, `"v1.4.0 rm","name"`, 1), nil, Latest{State: Unreadable}, "no tag or date"},
		{"too large", 200, `{"tag_name":"v1.4.0","body":"` + strings.Repeat("x", maxAnswer) + `"}`, nil, Latest{State: Unreadable}, "larger than 1 MiB"},
		{"a redirect is not followed", 302, ``, map[string]string{"Location": "https://evil.example/latest"}, Latest{State: Unreadable}, "HTTP 302"},
	} {
		srv, _ := stand(t, c.status, c.body, c.header)
		got := New(srv.URL, nil).Latest(context.Background(), false)
		if got.State != c.want.State || got.Tag != c.want.Tag || got.NotesURL != c.want.NotesURL || got.Installable != c.want.Installable ||
			!strings.Contains(got.Detail, c.detail) || got.CheckedAt.IsZero() {
			t.Fatalf("%s: %+v", c.name, got)
		}
		if c.want.State == Found && !got.Published.Equal(time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)) {
			t.Fatalf("%s: published %v", c.name, got.Published)
		}
	}
}

func TestLatestSaysWhenGitHubCannotBeReached(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	got := New("http://"+addr+"/repos/CodeWithJuber/sifruno/releases/latest", nil).Latest(context.Background(), false)
	if got.State != Unreachable || !strings.Contains(got.Detail, "connection refused") || strings.Contains(got.Detail, addr+"/repos") {
		t.Fatalf("%+v", got)
	}
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if got = New(slow.URL, nil).Latest(ctx, false); got.State != Unreachable || !strings.Contains(got.Detail, "no answer within") {
		t.Fatalf("%+v", got)
	}
}

func TestLatestKeepsItsAnswer(t *testing.T) {
	srv, asked := stand(t, 200, releaseJSON, nil)
	f := New(srv.URL, nil)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	f.now = func() time.Time { return now }
	f.Latest(context.Background(), false)
	f.Latest(context.Background(), false)
	f.Latest(context.Background(), true) // Check again, too soon: the kept answer
	if asked.Load() != 1 {
		t.Fatalf("asked %d times", asked.Load())
	}
	now = now.Add(minRefresh)
	f.Latest(context.Background(), true) // Check again, 30 seconds on
	now = now.Add(keepFound - time.Second)
	f.Latest(context.Background(), false)
	if asked.Load() != 2 {
		t.Fatalf("asked %d times", asked.Load())
	}
	now = now.Add(time.Second)
	if got := f.Latest(context.Background(), false); asked.Load() != 3 || !got.CheckedAt.Equal(now) {
		t.Fatalf("asked %d times, %+v", asked.Load(), got)
	}
}

func TestLatestKeepsAProblemForAMinute(t *testing.T) {
	srv, asked := stand(t, 502, "", nil)
	f := New(srv.URL, nil)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	f.now = func() time.Time { return now }
	f.Latest(context.Background(), false)
	now = now.Add(keepProblem - time.Second)
	f.Latest(context.Background(), false)
	if asked.Load() != 1 {
		t.Fatalf("asked %d times", asked.Load())
	}
	now = now.Add(time.Second)
	f.Latest(context.Background(), false)
	if asked.Load() != 2 {
		t.Fatalf("asked %d times", asked.Load())
	}
}

func TestKeptNeverAsks(t *testing.T) {
	srv, asked := stand(t, 200, releaseJSON, nil)
	f := New(srv.URL, nil)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	f.now = func() time.Time { return now }
	if got, ok := f.Kept(); ok || got != (Latest{}) || asked.Load() != 0 {
		t.Fatalf("before any question: %+v %v, asked %d", got, ok, asked.Load())
	}
	f.Latest(context.Background(), false)
	at := now
	now = now.Add(30 * 24 * time.Hour) // far past keepFound
	// A question in progress holds the lock; Kept does not wait for it.
	f.mu.Lock()
	got, ok := f.Kept()
	f.mu.Unlock()
	if !ok || got.State != Found || got.Tag != "v1.4.0" || !got.CheckedAt.Equal(at) || asked.Load() != 1 {
		t.Fatalf("%+v %v, asked %d", got, ok, asked.Load())
	}
	// A failure after it leaves the release that was named.
	srv.Close()
	if last := f.Latest(context.Background(), true); last.State == Found {
		t.Fatalf("%+v", last)
	}
	if got, ok := f.Kept(); !ok || got.Tag != "v1.4.0" || !got.CheckedAt.Equal(at) {
		t.Fatalf("after a failure: %+v %v", got, ok)
	}
}
