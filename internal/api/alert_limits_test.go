package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/alerts"
)

func limitsBody(disk, websiteDisk, traffic, revision any) map[string]any {
	return map[string]any{"disk": disk, "website_disk": websiteDisk, "website_traffic": traffic, "expected_revision": revision}
}

func TestAlertLimits(t *testing.T) {
	f, e, _, site := alertsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	// Without a place to keep them: 503, and the alerts go on.
	if w := websiteRequest(f.handler, "GET", alertLimitsPath, nil, cookie, ""); w.Code != 503 {
		t.Fatalf("no store: %d", w.Code)
	}
	store, err := alerts.OpenLimits(filepath.Dir(e.Store().Path()))
	if err != nil {
		t.Fatal(err)
	}
	e.UseLimits(store)
	read := func(w *httptest.ResponseRecorder) AlertLimits {
		t.Helper()
		var out AlertLimits
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return out
	}
	standard := alerts.Limits{Disk: 85, WebsiteDisk: 80, WebsiteTraffic: 80}
	if got := read(websiteRequest(f.handler, "GET", alertLimitsPath, nil, cookie, "")); got != (AlertLimits{85, 80, 80, standard, 0}) {
		t.Fatalf("at first: %+v", got)
	}
	want := AlertLimits{95, 90, 70, standard, 1}
	if got := read(websiteRequest(f.handler, "POST", alertLimitsPath, limitsBody(95, 90, 70, 0), cookie, csrf)); got != want {
		t.Fatalf("saved: %+v", got)
	}

	for name, c := range map[string]struct {
		body     any
		code     int
		location string
	}{
		"stale":           {limitsBody(80, 80, 80, 0), 409, ""},
		"too low":         {limitsBody(49, 80, 80, 1), 422, "body.disk"},
		"too high":        {limitsBody(80, 100, 80, 1), 422, "body.website_disk"},
		"zero":            {limitsBody(80, 80, 0, 1), 422, "body.website_traffic"},
		"one is missing":  {map[string]any{"disk": 80, "website_disk": 80, "expected_revision": 1}, 422, ""},
		"no revision":     {map[string]any{"disk": 80, "website_disk": 80, "website_traffic": 80}, 422, ""},
		"not a number":    {limitsBody("80", 80, 80, 1), 422, ""},
		"a part of one":   {limitsBody(80.5, 80, 80, 1), 422, ""},
		"a key too many":  {map[string]any{"disk": 80, "website_disk": 80, "website_traffic": 80, "expected_revision": 1, "x": 1}, 422, ""},
		"without a token": {nil, 403, ""},
	} {
		token := csrf
		if c.body == nil {
			c.body, token = limitsBody(80, 80, 80, 1), ""
		}
		w := websiteRequest(f.handler, "POST", alertLimitsPath, c.body, cookie, token)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.location) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if got := read(websiteRequest(f.handler, "GET", alertLimitsPath, nil, cookie, "")); got != want {
		t.Fatalf("a refused save changed them: %+v", got)
	}

	if err := os.WriteFile(store.Path(), []byte("{damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, w := range []*httptest.ResponseRecorder{websiteRequest(f.handler, "GET", alertLimitsPath, nil, cookie, ""), websiteRequest(f.handler, "POST", alertLimitsPath, limitsBody(80, 80, 80, 1), cookie, csrf)} {
		if w.Code != 503 || !strings.Contains(problemDetail(t, w), "85% for the server's disk") || !strings.HasPrefix(problemTechnical(t, w), store.Path()+": ") {
			t.Fatalf("damaged: %d %s", w.Code, w.Body.String())
		}
	}
	// The alerts themselves still run.
	e.RunOnce(context.Background())
	if got := readAlerts(t, websiteRequest(f.handler, "GET", alertsPath, nil, cookie, "")); len(got.Findings) != 1 {
		t.Fatalf("%+v", got.Findings)
	}

	customer, token := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	for _, method := range []string{"GET", "POST"} {
		var body any
		if method == "POST" {
			body = limitsBody(80, 80, 80, 1)
		}
		if w := websiteRequest(f.handler, method, alertLimitsPath, body, customer, token); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Errorf("a customer's %s: %d %s", method, w.Code, w.Body.String())
		}
		if w := websiteRequest(f.handler, method, alertLimitsPath, body, nil, ""); w.Code != 401 {
			t.Errorf("no session, %s: %d", method, w.Code)
		}
	}
}
