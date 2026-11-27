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

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/olsweb"
)

// fakePHP is the Linux side of PHP versions for tests: installed is what
// InstalledPHP reports; an install adds its version unless fail is set.
type fakePHP struct {
	mu        sync.Mutex
	installed []string
	fail      string // dnf's output for a failed install
	missing   bool   // dnf succeeds, the binary does not appear
	gate      chan struct{}
	started   chan struct{}
	ran       []string
}

func (f *fakePHP) InstalledPHP() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.installed)
}

func (f *fakePHP) InstallPHP(ctx context.Context, version string) (string, error) {
	f.mu.Lock()
	f.ran = append(f.ran, version)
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
	if !f.missing {
		f.installed = append(f.installed, version)
	}
	return "", nil
}

func phpStore(t *testing.T, installed ...string) (*store, *fakePHP) {
	t.Helper()
	s, _, _ := setupStore(t)
	f := &fakePHP{installed: installed}
	s.php = f
	return s, f
}

func TestPHPPackagesAreFixedPerListedVersion(t *testing.T) {
	if !slices.Equal(olsweb.PHPVersions, []string{"7.4", "8.0", "8.1", "8.2", "8.3", "8.4"}) {
		t.Fatalf("the list changed: %v", olsweb.PHPVersions)
	}
	for _, v := range olsweb.PHPVersions {
		pkgs, ok := phpPackages(v)
		name := "lsphp" + strings.ReplaceAll(v, ".", "")
		if !ok || pkgs[0] != name {
			t.Fatalf("%s: %v %v", v, pkgs, ok)
		}
		for _, want := range []string{"common", "mysqlnd", "gd", "mbstring", "xml", "opcache", "intl", "zip"} {
			if !slices.Contains(pkgs, name+"-"+want) {
				t.Fatalf("%s lacks %s: %v", v, want, pkgs)
			}
		}
		if slices.Contains(pkgs, name+"-json") != (v == "7.4") {
			t.Fatalf("%s: json is its own package only for 7.4: %v", v, pkgs)
		}
		for _, p := range pkgs {
			if !strings.HasPrefix(p, name) || strings.ContainsAny(p, " /*.") {
				t.Fatalf("%s: package %q", v, p)
			}
		}
	}
	for _, v := range []string{"", "7.3", "8.5", "8", "83", "8.3 ", " 8.3", "8.3.1", "../8.3", "8.3*", "lsphp83", "5.6"} {
		if pkgs, ok := phpPackages(v); ok || pkgs != nil {
			t.Fatalf("%q was accepted: %v", v, pkgs)
		}
	}
}

func TestInstallPHPRefusesAnUnlistedVersionBeforeAnything(t *testing.T) {
	s, f := phpStore(t, "8.3")
	for _, v := range []string{"7.3", "8.5", "5.6", "", "8.3; rm -rf /", "lsphp74"} {
		_, err := s.installPHP(context.Background(), PHPInstallInput{Version: v, Reason: "Test"}, "admin")
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: %v", v, err)
		}
	}
	if _, err := s.installPHP(context.Background(), PHPInstallInput{Version: "7.4"}, "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no reason: %v", err)
	}
	if _, err := s.installPHP(context.Background(), PHPInstallInput{Version: "7.4", Reason: "Test"}, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no actor: %v", err)
	}
	if len(f.ran) != 0 {
		t.Fatalf("dnf ran: %v", f.ran)
	}
	events, err := s.phpEvents()
	if err != nil || len(events) != 0 {
		t.Fatalf("journaled: %v %v", events, err)
	}
}

func TestInstallPHPJournalsTheIntentAndTheResult(t *testing.T) {
	s, f := phpStore(t, "8.3")
	res, err := s.installPHP(context.Background(), PHPInstallInput{Version: "7.4", Reason: "Move example.com, which runs PHP 7.4"}, "admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if res.Version != "7.4" || !slices.Equal(res.Installed, []string{"7.4", "8.3"}) || !slices.Equal(f.ran, []string{"7.4"}) {
		t.Fatalf("%+v %v", res, f.ran)
	}
	st, err := s.phpStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(st.Installed, []string{"7.4", "8.3"}) || !slices.Equal(st.Installable, olsweb.PHPVersions) || st.Installing != "" || len(st.Recent) != 2 {
		t.Fatalf("%+v", st)
	}
	intent, result := st.Recent[0], st.Recent[1]
	if intent.Status != "intended" || result.Status != "succeeded" || intent.OperationID != result.OperationID || intent.Sequence+1 != result.Sequence ||
		result.Version != "7.4" || result.Actor != "admin@example.com" || result.Reason != "Move example.com, which runs PHP 7.4" || result.Detail != "" {
		t.Fatalf("%+v %+v", intent, result)
	}
}

func TestInstallPHPFailureSaysWhyAndIsJournaled(t *testing.T) {
	s, f := phpStore(t, "8.3")
	f.fail = "Error:\n Problem: nothing provides libonig.so.105()(64bit) needed by lsphp74-mbstring\x1b[0m"
	_, err := s.installPHP(context.Background(), PHPInstallInput{Version: "7.4", Reason: "Test"}, "admin")
	var failed *PHPInstallError
	if !errors.As(err, &failed) || !strings.Contains(failed.Detail, "nothing provides libonig.so.105") || strings.ContainsAny(failed.Detail, "\n\x1b") {
		t.Fatalf("%v", err)
	}
	events, _ := s.phpEvents()
	if len(events) != 2 || events[1].Status != "failed" || !strings.Contains(events[1].Detail, "libonig") {
		t.Fatalf("%+v", events)
	}
	// dnf succeeded, but the version's lsphp is not there: a failure too.
	f.fail, f.missing = "", true
	_, err = s.installPHP(context.Background(), PHPInstallInput{Version: "8.0", Reason: "Test"}, "admin")
	if !errors.As(err, &failed) || !strings.Contains(failed.Detail, "/usr/local/lsws/lsphp80/bin/lsphp") {
		t.Fatalf("%v", err)
	}
}

func TestInstallPHPRunsOneAtATime(t *testing.T) {
	s, f := phpStore(t, "8.3")
	f.gate, f.started = make(chan struct{}), make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		_, err := s.installPHP(context.Background(), PHPInstallInput{Version: "7.4", Reason: "Test"}, "admin")
		done <- err
	}()
	<-f.started
	st, _ := s.phpStatus(context.Background())
	if st.Installing != "7.4" {
		t.Fatalf("installing %q", st.Installing)
	}
	if _, err := s.installPHP(context.Background(), PHPInstallInput{Version: "8.1", Reason: "Test"}, "admin"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second install: %v", err)
	}
	close(f.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.ran, []string{"7.4"}) {
		t.Fatalf("%v", f.ran)
	}
}

func TestInstallPHPFinishesWhenTheCallerGivesUp(t *testing.T) {
	s, f := phpStore(t, "8.3")
	f.gate, f.started = make(chan struct{}), make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.installPHP(ctx, PHPInstallInput{Version: "8.1", Reason: "Test"}, "admin")
		done <- err
	}()
	<-f.started
	cancel()
	close(f.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	events, _ := s.phpEvents()
	if len(events) != 2 || events[1].Status != "succeeded" {
		t.Fatalf("%+v", events)
	}
}

func TestPHPInstallInterruptedIsMarkedAtStart(t *testing.T) {
	s, _ := phpStore(t, "8.3")
	if err := s.appendPHPEvent(PHPEvent{OperationID: strings.Repeat("a", 32), Version: "7.4", Status: "intended", Actor: "admin", Reason: "Test"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.reconcilePHPInstalls(); err != nil {
			t.Fatal(err)
		}
	}
	events, _ := s.phpEvents()
	if len(events) != 2 || events[1].Status != "interrupted" || events[1].OperationID != events[0].OperationID || events[1].Detail == "" {
		t.Fatalf("%+v", events)
	}
}

func TestPHPJournalKeepsTheNewestRows(t *testing.T) {
	s, _ := phpStore(t, "8.3")
	for i := range maxPHPEvents + 10 {
		if _, err := s.installPHP(context.Background(), PHPInstallInput{Version: olsweb.PHPVersions[i%len(olsweb.PHPVersions)], Reason: "Test"}, "admin"); err != nil {
			t.Fatal(err)
		}
	}
	events, err := s.phpEvents()
	if err != nil || len(events) != maxPHPEvents || events[len(events)-1].Sequence != 2*(maxPHPEvents+10) {
		t.Fatalf("%d rows, %v", len(events), err)
	}
	st, _ := s.phpStatus(context.Background())
	if len(st.Recent) != recentPHPEvents || st.Recent[len(st.Recent)-1].Sequence != events[len(events)-1].Sequence {
		t.Fatalf("%d recent", len(st.Recent))
	}
}

func TestPHPJournalRefusesARowItDidNotWrite(t *testing.T) {
	s, _ := phpStore(t, "8.3")
	if err := s.appendPHPEvent(PHPEvent{OperationID: strings.Repeat("b", 32), Version: "7.4", Status: "intended", Actor: "admin", Reason: "Test"}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(PHPEvent{Sequence: 2, OperationID: strings.Repeat("b", 32), Version: "5.6", Status: "succeeded", Actor: "admin", Reason: "Test", RecordedAt: time.Now()})
		return tx.Bucket(phpBucket).Put(phpKey(2), raw)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.phpStatus(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("%v", err)
	}
}

func TestPHPOffWithoutTheInstaller(t *testing.T) {
	s, _, _ := setupStore(t)
	if _, err := s.phpStatus(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := s.installPHP(context.Background(), PHPInstallInput{Version: "7.4", Reason: "Test"}, "admin"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestPHPRoutes(t *testing.T) {
	s, f := phpStore(t, "8.3")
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
	rec := call("GET", "/v1/php", "")
	var st PHPStatus
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &st) != nil || !slices.Equal(st.Installed, []string{"8.3"}) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{
		`{"input":{"version":"7.3","reason":"Test"},"actor":"admin"}`,
		`{"input":{"version":"7.4","reason":"Test","packages":["bash"]},"actor":"admin"}`,
		`{"input":{"version":"7.4"},"actor":"admin"}`,
		`{"input":{"Version":"7.4","reason":"Test"},"actor":"admin"}`,
	} {
		if rec = call("POST", "/v1/php/install", body); rec.Code != 400 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if len(f.ran) != 0 {
		t.Fatalf("dnf ran: %v", f.ran)
	}
	rec = call("POST", "/v1/php/install", `{"input":{"version":"7.4","reason":"Test"},"actor":"admin"}`)
	var res PHPInstallResult
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &res) != nil || !slices.Equal(res.Installed, []string{"7.4", "8.3"}) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	f.fail = "No match for argument: lsphp80-intl"
	rec = call("POST", "/v1/php/install", `{"input":{"version":"8.0","reason":"Test"},"actor":"admin"}`)
	var failure struct{ Error, Detail string }
	if rec.Code != 422 || json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure.Error != "php_install_failed" || failure.Detail != "No match for argument: lsphp80-intl" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestWebChangeToAPHPVersionNotInstalledIsRefusedBeforeAnything(t *testing.T) {
	s, _ := webStore(t)
	s.php = &fakePHP{installed: []string{"8.3"}}
	a := createFixture(t, s)
	before := len(historyOf(t, s, a.ID))
	_, err := s.setWeb(context.Background(), a.ID, WebInput{PHPVersion: "7.4", QuotaMiB: 200, ExpectedRevision: a.Revision, Reason: "Go live"}, "test operator")
	if !errors.Is(err, ErrPHPMissing) {
		t.Fatalf("%v", err)
	}
	r := recordFor(t, s, a.ID)
	if r.Pending != nil || r.Web.PHPVersion != "" || r.Account.State != "active" || len(historyOf(t, s, a.ID)) != before {
		t.Fatalf("something changed: %+v", r)
	}
	// Once the version is installed, the same change goes live with it.
	if _, err = s.installPHP(context.Background(), PHPInstallInput{Version: "7.4", Reason: "Test"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	got, err := s.setWeb(context.Background(), a.ID, WebInput{PHPVersion: "7.4", QuotaMiB: 200, ExpectedRevision: a.Revision, Reason: "Go live"}, "test operator")
	if err != nil || got.Web.PHPVersion != "7.4" {
		t.Fatalf("%+v %v", got, err)
	}
	rec := httptest.NewRecorder()
	writeError(rec, ErrPHPMissing)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"php_missing"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
