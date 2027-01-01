package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/usagedays"
)

type usageAnswer struct{ items []hostaccounts.SiteUsage }

func (u *usageAnswer) UsageAll(context.Context) ([]hostaccounts.SiteUsage, error) {
	return u.items, nil
}

func TestWebsiteUsageHistory(t *testing.T) {
	f, runner, broker := sitesFixture(t)
	mine := makeSite(t, runner, "example.com", "8.3").Result.AccountID
	other := makeSite(t, runner, "other.example", "8.3").Result.AccountID
	now := time.Date(2026, 12, 31, 9, 0, 0, 0, time.Local)
	usage := &usageAnswer{}
	dir := filepath.Join(realTempDir(t), "usage-days")
	recorder, err := usagedays.Open(usagedays.Config{Dir: dir, Usage: usage, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer recorder.Close()
	options := Options{Operator: f.manager, Accounts: broker, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}, UsageHistory: recorder}
	f.handler = New(options)
	admin, csrf := websiteSignIn(t, f)
	path := func(id string) string { return "/api/v1/websites/sites/" + id + "/usage-history" }
	read := func(id string) string {
		t.Helper()
		w := websiteRequest(f.handler, "GET", path(id), nil, admin, "")
		var out map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		delete(out, "$schema")
		b, _ := json.Marshal(out)
		return string(b)
	}
	if got := read(mine); got != `{"days":[],"months":[],"today":"2026-12-31"}` {
		t.Fatalf("before a reading: %s", got)
	}
	record := func(at time.Time, month string, traffic int64) {
		t.Helper()
		now = at
		usage.items = []hostaccounts.SiteUsage{{AccountID: mine, DiskUsedKiB: 2048, TrafficMonth: month, TrafficBytes: traffic, TrafficComplete: true}}
		if !recorder.Record(context.Background()) {
			t.Fatal("not recorded")
		}
	}
	record(now, "2026-12", 5000)
	record(now.Add(time.Hour), "2026-12", 5400)
	// Two days later: what January has so far is of both its days.
	record(now.Add(48*time.Hour), "2027-01", 70)
	want := `{"days":[{"date":"2026-12-31","disk_bytes":2097152,"part":true,"traffic_bytes":400},{"date":"2027-01-02","disk_bytes":2097152,"includes_earlier":true,"traffic_bytes":70}],` +
		`"months":[{"highest_disk_bytes":2097152,"month":"2026-12","traffic_bytes":5400},{"highest_disk_bytes":2097152,"month":"2027-01","traffic_bytes":70}],"since":"2026-12-31","today":"2027-01-02"}`
	if got := read(mine); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}

	// A customer reads its own website only; another's and none look alike.
	customer, _ := customerSession(t, f, admin, csrf, "alice", loopback(f), mine)
	if w := websiteRequest(f.handler, "GET", path(mine), nil, customer, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"traffic_bytes":5400`) {
		t.Fatalf("own: %d %s", w.Code, w.Body.String())
	}
	theirs := websiteRequest(f.handler, "GET", path(other), nil, customer, "")
	none := websiteRequest(f.handler, "GET", path(strings.Repeat("0", 32)), nil, customer, "")
	if theirs.Code != 404 || none.Code != 404 || theirs.Body.String() != none.Body.String() {
		t.Fatalf("another's %d, none %d", theirs.Code, none.Code)
	}
	if w := websiteRequest(f.handler, "GET", path(mine), nil, nil, ""); w.Code != 401 {
		t.Fatalf("without a session: %d", w.Code)
	}

	// Unreadable is said, and is not an empty history.
	file := filepath.Join(dir, mine)
	if os.Geteuid() != 0 {
		if err := os.Chmod(file, 0); err != nil {
			t.Fatal(err)
		}
		if w := websiteRequest(f.handler, "GET", path(mine), nil, admin, ""); w.Code != 503 || problemDetail(t, w) != usageHistoryUnread {
			t.Fatalf("unreadable: %d %s", w.Code, w.Body.String())
		}
	}
	options.UsageHistory = nil
	f.handler = New(options)
	admin, _ = websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "GET", path(mine), nil, admin, ""); w.Code != 503 || problemDetail(t, w) != usageHistoryMissing {
		t.Fatalf("without a recorder: %d %s", w.Code, w.Body.String())
	}
}
