package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeUpdater is the Linux side of updates for tests: running is the
// unit's state, status and log the updater's files; a start records its
// tag and runs the unit unless fail is set.
type fakeUpdater struct {
	mu          sync.Mutex
	running     bool
	status, log []byte
	fail        string
	gate        chan struct{}
	started     chan struct{}
	ran         []string
}

func (f *fakeUpdater) UpdateRunning(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running, nil
}

func (f *fakeUpdater) UpdateFiles() ([]byte, []byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, f.log, nil
}

func (f *fakeUpdater) StartUpdate(_ context.Context, tag string) (string, error) {
	f.mu.Lock()
	f.ran = append(f.ran, tag)
	gate, started := f.gate, f.started
	f.mu.Unlock()
	if started != nil {
		started <- struct{}{}
	}
	if gate != nil {
		<-gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != "" {
		return f.fail, ErrUnavailable
	}
	f.running = true
	return "", nil
}

func updateStore(t *testing.T, installed string) (*store, *fakeUpdater) {
	t.Helper()
	s, _, _ := setupStore(t)
	f := &fakeUpdater{}
	s.update = f
	before := installedRelease
	installedRelease = func() string { return installed }
	t.Cleanup(func() { installedRelease = before })
	return s, f
}

func TestUpdateRunArgsAreFixedAndTakeOnlyAReleaseTag(t *testing.T) {
	args, ok := updateRunArgs("v1.2.3")
	want := []string{"--quiet", "--no-ask-password", "--collect", "--unit=sifruno-update.service", "--description=Sifruno update",
		"--property=Type=exec", "--property=RuntimeMaxSec=1h", "--", "/usr/local/lib/sifruno/bin/sifruno-update", "v1.2.3"}
	if !ok || !slices.Equal(args, want) {
		t.Fatalf("%q %v", args, ok)
	}
	for _, tag := range []string{"", "latest", "1.2.3", "v1.2", "v1.2.3.4", "v1.2.3-rc1", "v1.2.3 ", " v1.2.3", "v1.2.3\n", "v12345.0.0",
		"--unit=x", "v1.2.3;id", "v1.2.3/../x", "V1.2.3", "v١.2.3"} {
		if args, ok := updateRunArgs(tag); ok || args != nil {
			t.Fatalf("%q: %q", tag, args)
		}
	}
}

func TestUpdateUnitStates(t *testing.T) {
	for state, want := range map[string]bool{"active": true, "activating": true, "deactivating": true, "reloading": true, "refreshing": true, "inactive": false, "failed": false} {
		if running, ok := updateUnitActive(state); !ok || running != want {
			t.Fatalf("%s: %v %v", state, running, ok)
		}
	}
	for _, state := range []string{"", "unknown", "Active", "active\nfailed"} {
		if _, ok := updateUnitActive(state); ok {
			t.Fatalf("%q read as a state", state)
		}
	}
}

func TestUpdateStatusFileIsReadStrictly(t *testing.T) {
	good := map[string]updateFile{
		"state=running\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\n":                                          {state: "running", tag: "v1.2.3"},
		"state=succeeded\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\nfinished=2026-12-08T10:03:00Z\nexit=0\n": {state: "succeeded", tag: "v1.2.3", exit: 0},
		"state=failed\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\nfinished=2026-12-08T10:03:00Z\nexit=1\n":    {state: "failed", tag: "v1.2.3", exit: 1},
	}
	for text, want := range good {
		f, err := parseUpdateFile([]byte(text))
		if err != nil || f.state != want.state || f.tag != want.tag || f.exit != want.exit || f.started.IsZero() {
			t.Fatalf("%q: %+v %v", text, f, err)
		}
	}
	for _, text := range []string{
		"",
		"state=running\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z",                                                     // no final newline
		"state=running\ntag=v1.2.3\n",                                                                                 // no start
		"state=running\ntag=latest\nstarted=2026-12-08T10:00:00Z\n",                                                   // not a tag
		"state=done\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\n",                                                      // not a state
		"state=running\nstate=running\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\n",                                    // a key twice
		"state=running\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\nuser=root\n",                                        // a key it does not write
		"state=running\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\nexit=0\n",                                           // an exit while running
		"state=succeeded\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\n",                                                 // finished without its end
		"state=succeeded\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\nfinished=2026-12-08T10:03:00Z\nexit=1\n",          // succeeded, exit 1
		"state=failed\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\nfinished=2026-12-08T10:03:00Z\nexit=0\n",             // failed, exit 0
		"state=failed\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\nfinished=2026-12-08T10:03:00Z\nexit=01\n",            // not as written
		"state=failed\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\nfinished=2026-12-08T10:03:00Z\nexit=256\n",           // not an exit status
		"state=running\ntag=v1.2.3\nstarted=yesterday\n",                                                              // not a time
		"state=running\ntag=v1.2.3\nstarted=2026-12-08T10:00:00Z\n" + strings.Repeat("#", maxUpdateStatusFile) + "\n", // too long
	} {
		if f, err := parseUpdateFile([]byte(text)); err == nil {
			t.Fatalf("%q read as %+v", text, f)
		}
	}
}

func TestUpdateLogEndKeepsTheLastPrintableLines(t *testing.T) {
	var b strings.Builder
	for i := range 100 {
		b.WriteString("line " + strings.Repeat("x", i%3) + "\x1b[31m\tred\x00\n")
	}
	got := updateLogEnd([]byte(b.String()))
	lines := strings.Split(got, "\n")
	if len(lines) != updateLogLines || strings.ContainsAny(got, "\x1b\x00\t") || strings.Contains(got, "[31m") || !strings.HasSuffix(lines[len(lines)-1], " red") {
		t.Fatalf("%d lines: %q", len(lines), got)
	}
	long := strings.Repeat(strings.Repeat("y", 1000)+"\n", 20)
	if got = updateLogEnd([]byte(long)); len(got) > maxUpdateLog || strings.HasPrefix(got, "\n") || len(strings.Split(got, "\n")[0]) != 1000 {
		t.Fatalf("%d bytes, starts %q", len(got), got[:10])
	}
}

func TestUpdateStatusPutsUnitFilesAndJournalTogether(t *testing.T) {
	requested := []UpdateEvent{{Sequence: 1, OperationID: strings.Repeat("a", 32), Tag: "v1.2.4", Status: "requested", Actor: "admin", Reason: "Update", RecordedAt: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}}
	runningFile := []byte("state=running\ntag=v1.2.4\nstarted=2026-12-08T10:00:01Z\n")
	doneFile := []byte("state=succeeded\ntag=v1.2.3\nstarted=2026-12-01T10:00:00Z\nfinished=2026-12-01T10:03:00Z\nexit=0\n")
	failedFile := []byte("state=failed\ntag=v1.2.4\nstarted=2026-12-08T10:00:01Z\nfinished=2026-12-08T10:01:00Z\nexit=1\n")
	for _, c := range []struct {
		name      string
		running   bool
		file, log []byte
		state     string
		tag       string
		exit      int
		hasLog    bool
	}{
		{"nothing yet", false, nil, nil, "none", "", 0, false},
		{"running", true, runningFile, []byte("== Downloading Sifruno v1.2.4\n"), "running", "v1.2.4", 0, true},
		{"just started: the file is the last run's", true, doneFile, []byte("old\n"), "running", "v1.2.4", 0, false},
		{"succeeded", false, doneFile, []byte("Sifruno v1.2.3 is installed.\n"), "succeeded", "v1.2.3", 0, true},
		{"failed", false, failedFile, []byte("get.sh: There is no release tarball\n"), "failed", "v1.2.4", 1, true},
		{"interrupted", false, runningFile, []byte("== Downloading\n"), "interrupted", "v1.2.4", 0, true},
	} {
		st, err := deriveUpdateStatus(c.running, c.file, c.log, requested)
		if err != nil || st.State != c.state || st.Tag != c.tag || st.ExitStatus != c.exit || (st.Log != "") != c.hasLog || len(st.Recent) != 1 {
			t.Fatalf("%s: %+v %v", c.name, st, err)
		}
	}
	if _, err := deriveUpdateStatus(false, []byte("state=what\n"), nil, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestStartUpdateJournalsAndStartsTheUnitOnce(t *testing.T) {
	s, f := updateStore(t, "v1.2.3")
	st, err := s.startUpdate(context.Background(), UpdateInput{Tag: "v1.2.4", Reason: "Update from the panel"}, "admin")
	if err != nil || st.State != "running" || st.Tag != "v1.2.4" || !slices.Equal(f.ran, []string{"v1.2.4"}) {
		t.Fatalf("%+v %v %v", st, err, f.ran)
	}
	events, err := s.updateEvents()
	if err != nil || len(events) != 1 || events[0].Status != "requested" || events[0].Actor != "admin" || events[0].Reason != "Update from the panel" {
		t.Fatalf("%+v %v", events, err)
	}
	// A second press while the unit runs starts nothing and journals nothing.
	if _, err = s.startUpdate(context.Background(), UpdateInput{Tag: "v1.2.4", Reason: "Again"}, "admin"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if events, _ = s.updateEvents(); len(events) != 1 || len(f.ran) != 1 {
		t.Fatalf("%+v %v", events, f.ran)
	}
}

func TestStartUpdateRefusesBeforeAnything(t *testing.T) {
	s, f := updateStore(t, "v1.2.3")
	for _, c := range []struct {
		in    UpdateInput
		actor string
		want  error
	}{
		{UpdateInput{Tag: "latest", Reason: "Update"}, "admin", ErrInvalid},
		{UpdateInput{Tag: "v1.2.4;reboot", Reason: "Update"}, "admin", ErrInvalid},
		{UpdateInput{Tag: "v1.2.4"}, "admin", ErrInvalid},
		{UpdateInput{Tag: "v1.2.4", Reason: "Update"}, "", ErrInvalid},
		{UpdateInput{Tag: "v1.2.3", Reason: "Same release"}, "admin", ErrUpdateNotNewer},
		{UpdateInput{Tag: "v1.1.9", Reason: "Older release"}, "admin", ErrUpdateNotNewer},
	} {
		if _, err := s.startUpdate(context.Background(), c.in, c.actor); !errors.Is(err, c.want) {
			t.Fatalf("%+v: %v", c.in, err)
		}
	}
	if events, err := s.updateEvents(); err != nil || len(events) != 0 || len(f.ran) != 0 {
		t.Fatalf("%+v %v %v", events, err, f.ran)
	}
	// A broker that is no release (a development build) takes any release.
	installedRelease = func() string { return "" }
	if _, err := s.startUpdate(context.Background(), UpdateInput{Tag: "v0.0.1", Reason: "First release"}, "admin"); err != nil {
		t.Fatal(err)
	}
}

func TestStartUpdateOneAtATime(t *testing.T) {
	s, f := updateStore(t, "")
	f.gate, f.started = make(chan struct{}), make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		_, err := s.startUpdate(context.Background(), UpdateInput{Tag: "v1.0.0", Reason: "First"}, "admin")
		done <- err
	}()
	<-f.started
	if _, err := s.startUpdate(context.Background(), UpdateInput{Tag: "v1.0.0", Reason: "Second"}, "admin"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	close(f.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStartUpdateThatDidNotStartIsJournaledWithItsDetail(t *testing.T) {
	s, f := updateStore(t, "")
	f.fail = "Failed to start transient service unit: Unit sifruno-update.service already exists."
	_, err := s.startUpdate(context.Background(), UpdateInput{Tag: "v1.0.0", Reason: "Update"}, "admin")
	var failed *UpdateStartError
	if !errors.As(err, &failed) || failed.Detail != f.fail {
		t.Fatalf("%v", err)
	}
	events, _ := s.updateEvents()
	if len(events) != 2 || events[0].Status != "requested" || events[1].Status != "not_started" || events[1].Detail != f.fail || events[1].OperationID != events[0].OperationID {
		t.Fatalf("%+v", events)
	}
}

func TestUpdateJournalKeepsTheNewestRows(t *testing.T) {
	s, f := updateStore(t, "")
	for i := range maxUpdateEvents + 5 {
		f.running = false
		if _, err := s.startUpdate(context.Background(), UpdateInput{Tag: "v1.0." + string(rune('0'+i%10)), Reason: "Update"}, "admin"); err != nil {
			t.Fatal(err)
		}
	}
	events, err := s.updateEvents()
	if err != nil || len(events) != maxUpdateEvents || events[len(events)-1].Sequence != maxUpdateEvents+5 {
		t.Fatalf("%d %v", len(events), err)
	}
	st, err := s.updateStatus(context.Background())
	if err != nil || len(st.Recent) != recentUpdateEvents {
		t.Fatalf("%d %v", len(st.Recent), err)
	}
}

func TestUpdateWithoutItsSystemIsUnavailable(t *testing.T) {
	s, _, _ := setupStore(t)
	if _, err := s.updateStatus(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := s.startUpdate(context.Background(), UpdateInput{Tag: "v1.0.0", Reason: "Update"}, "admin"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestUpdateRoutes(t *testing.T) {
	s, f := updateStore(t, "v1.2.3")
	h := handler(s)
	call := func(method, path, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://unix"+path, strings.NewReader(payload))
		req.Host = "unix"
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := call("GET", "/v1/update", "")
	var st UpdateStatus
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &st) != nil || st.State != "none" || st.Recent == nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{
		`{"input":{"tag":"latest","reason":"Test"},"actor":"admin"}`,
		`{"input":{"tag":"v1.2.4","reason":"Test","url":"https://example.net/x.tar.gz"},"actor":"admin"}`,
		`{"input":{"tag":"v1.2.4"},"actor":"admin"}`,
		`{"input":{"Tag":"v1.2.4","reason":"Test"},"actor":"admin"}`,
		`{"input":{"tag":["v1.2.4"],"reason":"Test"},"actor":"admin"}`,
	} {
		if rec = call("POST", "/v1/update", body); rec.Code != 400 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec = call("POST", "/v1/update", `{"input":{"tag":"v1.2.2","reason":"Test"},"actor":"admin"}`); rec.Code != 409 || !strings.Contains(rec.Body.String(), "update_not_newer") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(f.ran) != 0 {
		t.Fatalf("started: %v", f.ran)
	}
	f.fail = "System has not been booted with systemd as init system (PID 1). Can't operate."
	rec = call("POST", "/v1/update", `{"input":{"tag":"v1.2.4","reason":"Test"},"actor":"admin"}`)
	var failure struct{ Error, Detail string }
	if rec.Code != 422 || json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure.Error != "update_not_started" || failure.Detail != f.fail {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	f.fail = ""
	rec = call("POST", "/v1/update", `{"input":{"tag":"v1.2.4","reason":"Test"},"actor":"admin"}`)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &st) != nil || st.State != "running" || st.Tag != "v1.2.4" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec = call("POST", "/v1/update", `{"input":{"tag":"v1.2.4","reason":"Test"},"actor":"admin"}`); rec.Code != 409 || !strings.Contains(rec.Body.String(), `"conflict"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

var _ UpdateService = (*client)(nil)
