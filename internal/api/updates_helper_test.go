package api

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"sifruno/internal/updates"
)

// helperFixture is the updates fixture with a panel that can restart itself
// and has run for up; restarts counts what the route asked for.
func helperFixture(t *testing.T, up time.Duration) (siteFixture, *int, Website) {
	t.Helper()
	feed := githubStandIn(t, 200, "v1.3.0")
	f, broker, site := updatesFixture(t, "v1.2.3", feed)
	restarts := new(int)
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Releases: updates.New(feed, nil), AllowedOrigins: []string{"http://127.0.0.1:8080"}, RestartPanel: func() { *restarts++ }, Started: time.Now().Add(-up)})
	return f, restarts, site
}

func TestStartingAStoppedHelperRestartsThePanel(t *testing.T) {
	f, restarts, _ := helperFixture(t, time.Hour)
	updateStatusErr = errors.New("no answer")
	cookie, csrf := websiteSignIn(t, f)
	if got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, "")); !got.CanStartHelper {
		t.Fatalf("%+v", got)
	}
	// The CSRF header, and nothing in the body.
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates/helper", map[string]any{}, cookie, ""); w.Code != 403 || *restarts != 0 {
		t.Fatalf("no CSRF: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates/helper", map[string]any{"command": "id"}, cookie, csrf); w.Code < 400 || *restarts != 0 {
		t.Fatalf("a field: %d %s", w.Code, w.Body.String())
	}
	w := websiteRequest(f.handler, "POST", "/api/v1/updates/helper", map[string]any{}, cookie, csrf)
	var got HelperStart
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Restarting || *restarts != 1 {
		t.Fatalf("%d %s, %d restarts", w.Code, w.Body.String(), *restarts)
	}
}

func TestAHelperThatAnswersIsLeftAlone(t *testing.T) {
	f, restarts, _ := helperFixture(t, time.Hour)
	cookie, csrf := websiteSignIn(t, f)
	if got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, "")); got.CanStartHelper {
		t.Fatalf("%+v", got)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates/helper", map[string]any{}, cookie, csrf); w.Code != 409 || *restarts != 0 {
		t.Fatalf("%d %s, %d restarts", w.Code, w.Body.String(), *restarts)
	}
}

func TestPressesOneAfterTheOtherDoNotStopThePanel(t *testing.T) {
	f, restarts, _ := helperFixture(t, time.Minute)
	updateStatusErr = errors.New("no answer")
	cookie, csrf := websiteSignIn(t, f)
	if got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, "")); got.CanStartHelper || got.RunProblem == "" {
		t.Fatalf("%+v", got)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates/helper", map[string]any{}, cookie, csrf); w.Code != 409 || *restarts != 0 {
		t.Fatalf("%d %s, %d restarts", w.Code, w.Body.String(), *restarts)
	}
}

func TestStartingTheHelperIsForAdminsOnly(t *testing.T) {
	f, restarts, site := helperFixture(t, time.Hour)
	updateStatusErr = errors.New("no answer")
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates/helper", map[string]any{}, nil, ""); w.Code != 401 {
		t.Fatalf("no session: %d %s", w.Code, w.Body.String())
	}
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates/helper", map[string]any{}, cookie, csrf); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("customer: %d %s", w.Code, w.Body.String())
	}
	if *restarts != 0 {
		t.Fatalf("%d restarts", *restarts)
	}
}

func TestAPanelWithoutSystemdCannotStartTheHelper(t *testing.T) {
	f, _, _ := updatesFixture(t, "v1.2.3", githubStandIn(t, 200, "v1.3.0"))
	updateStatusErr = errors.New("no answer")
	cookie, csrf := websiteSignIn(t, f)
	if got := readUpdates(t, websiteRequest(f.handler, "GET", "/api/v1/updates", nil, cookie, "")); got.CanStartHelper {
		t.Fatalf("%+v", got)
	}
	if w := websiteRequest(f.handler, "POST", "/api/v1/updates/helper", map[string]any{}, cookie, csrf); w.Code != 503 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
