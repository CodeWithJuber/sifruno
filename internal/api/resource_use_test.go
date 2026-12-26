package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/siteuse"
)

// writeSlice puts one user slice's files under a cgroup root.
func writeSlice(t *testing.T, root string, uid int, usage, memory int) {
	t.Helper()
	dir := filepath.Join(root, "user.slice", "user-"+strconv.Itoa(uid)+".slice")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"cpu.stat": "usage_usec " + strconv.Itoa(usage) + "\nnr_throttled 0\n", "memory.current": strconv.Itoa(memory) + "\n",
		"memory.stat": "anon " + strconv.Itoa(memory) + "\n", "memory.events": "oom_kill 0\n", "pids.current": "3\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWebsiteResourceUse(t *testing.T) {
	f, runner, broker := sitesFixture(t)
	mine := makeSite(t, runner, "example.com", "8.3").Result.AccountID
	other := makeSite(t, runner, "other.example", "8.3").Result.AccountID
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "cgroup.controllers"), []byte("cpu memory\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// The stand-in's accounts have no UID or limits.
	broker.mu.Lock()
	for i := range broker.accounts {
		broker.accounts[i].UID = 20000 + i
		broker.accounts[i].Limits = hostaccounts.DefaultLimits
		if broker.accounts[i].ID == mine {
			writeSlice(t, root, 20000+i, 1000, 300<<20)
		}
	}
	broker.mu.Unlock()
	monitor, err := siteuse.New(siteuse.Config{Root: root, Dir: filepath.Join(realTempDir(t), "resource-use"), Accounts: broker})
	if err != nil {
		t.Fatal(err)
	}
	options := Options{Operator: f.manager, Accounts: broker, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}, ResourceUse: monitor}
	f.handler = New(options)
	admin, csrf := websiteSignIn(t, f)
	path := func(id string) string { return "/api/v1/websites/sites/" + id + "/resource-use" }

	read := func(id string) WebsiteResourceUse {
		t.Helper()
		w := websiteRequest(f.handler, "GET", path(id), nil, admin, "")
		var out WebsiteResourceUse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return out
	}
	// Before the first reading: nothing is claimed.
	if got := read(mine); !got.Available || got.Now != nil || got.Day.Points == nil || len(got.Day.Points) != 0 || got.CPULimitPercent != 100 || got.MemoryLimitBytes != 1<<30 || got.ProcessLimit != 100 {
		t.Fatalf("before a reading: %+v", got)
	}
	monitor.Sample(context.Background())
	got := read(mine)
	if got.Now == nil || !got.Now.Running || got.Now.CPUPercent != nil || got.Now.MemoryBytes != 300<<20 || got.Now.Processes != 3 || len(got.Day.Points) != 1 || len(got.Week.Points) != 1 || got.Day.StepSeconds != 300 || got.Week.StepSeconds != 3600 {
		t.Fatalf("after a reading: %+v", got)
	}
	if _, err := time.Parse(time.RFC3339, got.Day.Points[0].Start); err != nil {
		t.Fatal(err)
	}
	if idle := read(other); idle.Now == nil || idle.Now.Running || idle.Now.CPUPercent == nil || *idle.Now.CPUPercent != 0 || idle.Now.MemoryBytes != 0 {
		t.Fatalf("the idle website: %+v", idle.Now)
	}

	if at, err := time.Parse(time.RFC3339, got.ServerTime); err != nil || time.Since(at) > time.Minute {
		t.Fatalf("server_time: %q", got.ServerTime)
	}
	// Stopped with no limit reached: the server ran short, and the list says
	// so apart from the website's own limit.
	events := filepath.Join(root, "user.slice", "user-20000.slice", "memory.events")
	for _, a := range broker.accounts {
		if a.ID == mine {
			events = filepath.Join(root, "user.slice", "user-"+strconv.Itoa(a.UID)+".slice", "memory.events")
		}
	}
	if err := os.WriteFile(events, []byte("oom 0\noom_kill 1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	monitor.Sample(context.Background())
	if after := read(mine); after.Day.ServerOOMKills != 1 || after.Day.OOMKills != 0 {
		t.Fatalf("a kill without a limit reached: %+v", after.Day)
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, admin, ""); !strings.Contains(w.Body.String(), `"at_limit":{"cpu":false,"memory":false,"server_memory":true}`) {
		t.Fatalf("the list: %s", w.Body.String())
	}

	// A customer reads its own website only; another's and none look alike.
	customer, _ := customerSession(t, f, admin, csrf, "alice", loopback(f), mine)
	if w := websiteRequest(f.handler, "GET", path(mine), nil, customer, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"memory_bytes":314572800`) {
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
	if w := websiteRequest(f.handler, "GET", path("../x"), nil, admin, ""); w.Code == 200 {
		t.Fatal("a path that is no account was read")
	}

	options.ResourceUse = nil
	f.handler = New(options)
	admin, _ = websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "GET", path(mine), nil, admin, ""); w.Code != 503 || problemDetail(t, w) != resourceUseMissing {
		t.Fatalf("without a monitor: %d %s", w.Code, w.Body.String())
	}
}
