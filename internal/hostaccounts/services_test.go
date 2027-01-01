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

// fakeServices is a server's services: what states says each does, and what
// a restart, the web server's test and a log answer.
type fakeServices struct {
	mu      sync.Mutex
	states  map[string]unitState // by word; none there is not installed
	ran     []string
	fail    error
	webFail error
	logs    []ServiceLogLine
	logErr  error
	during  func() // runs inside a restart
}

func (f *fakeServices) States(_ context.Context, services []hostService) ([]unitState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]unitState, len(services))
	for i, s := range services {
		out[i] = f.states[s.id]
	}
	return out, nil
}

func (f *fakeServices) Restart(_ context.Context, s hostService) error {
	f.mu.Lock()
	f.ran = append(f.ran, s.unit)
	during, fail := f.during, f.fail
	f.mu.Unlock()
	if during != nil {
		during()
	}
	return fail
}

func (f *fakeServices) TestWeb(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, "test")
	return f.webFail
}

func (f *fakeServices) Log(_ context.Context, s hostService, problems bool) ([]ServiceLogLine, error) {
	return f.logs, f.logErr
}

func servicesStore(t *testing.T) (*store, *fakeServices, *fakeUpdater) {
	t.Helper()
	s, _, _ := setupStore(t)
	on := func(unit string) unitState {
		return unitState{id: unit, present: true, state: "running", since: time.Unix(1798781139, 0).UTC()}
	}
	f := &fakeServices{states: map[string]unitState{
		"web": on("lshttpd.service"), "database": on("mariadb.service"), "email": on("stalwart.service"), "dns": on("pdns.service"),
		"cron": on("crond.service"), "ssh": on("sshd.service"), "panel": on("sifruno.service"), "helper": on("sifruno-broker.service"),
	}}
	u := &fakeUpdater{}
	s.services, s.update = f, u
	return s, f, u
}

func again(service string) RestartServiceInput {
	return RestartServiceInput{Service: service, Reason: "Test"}
}

func TestHostServicesAreTheOnesThisServerHas(t *testing.T) {
	s, f, _ := servicesStore(t)
	delete(f.states, "email")
	f.states["cron"] = unitState{id: "crond.service", present: true, state: "failed"}
	got, err := s.hostServicesNow(context.Background())
	if err != nil || !validHostServices(got) || got.Recent == nil {
		t.Fatalf("%+v %v", got, err)
	}
	var words []string
	for _, item := range got.Items {
		words = append(words, item.ID)
		if may := item.ID != "ssh" && item.ID != "panel" && item.ID != "helper"; item.Restart != may {
			t.Errorf("%s: restart %v", item.ID, item.Restart)
		}
	}
	if !slices.Equal(words, []string{"web", "database", "dns", "cron", "ssh", "panel", "helper"}) || got.Items[0].Unit != "lshttpd.service" || got.Items[3].State != "failed" {
		t.Fatalf("%+v", got.Items)
	}
	s.services = nil
	if _, err = s.hostServicesNow(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestRestartServiceRunsOneUnitAndJournalsIt(t *testing.T) {
	s, f, _ := servicesStore(t)
	got, err := s.restartService(context.Background(), again("database"), "admin:maryam")
	if err != nil || !slices.Equal(f.ran, []string{"mariadb.service"}) {
		t.Fatalf("%v %v", f.ran, err)
	}
	if len(got.Recent) != 2 || got.Recent[0].Status != "requested" || got.Recent[1].Status != "restarted" || got.Recent[0].OperationID != got.Recent[1].OperationID ||
		got.Recent[1].Service != "database" || got.Recent[1].Actor != "admin:maryam" || got.Recent[1].Reason != "Test" {
		t.Fatalf("%+v", got.Recent)
	}
	// The web server's settings are tested first, and every other service's
	// are not the web server's.
	f.ran = nil
	if _, err = s.restartService(context.Background(), again("web"), "admin"); err != nil || !slices.Equal(f.ran, []string{"test", "lsws.service"}) {
		t.Fatalf("%v %v", f.ran, err)
	}
	// Every lock is given back.
	for _, l := range []*sync.Mutex{&s.mu, &s.backupMu, &s.emailMu, &s.dnsMu, &s.servicesRun} {
		if !l.TryLock() {
			t.Fatal("a lock is still held")
		}
		l.Unlock()
	}
}

func TestRestartServiceTakesOnlyTheList(t *testing.T) {
	s, f, _ := servicesStore(t)
	for _, in := range []RestartServiceInput{
		again(""), again("ssh"), again("panel"), again("helper"), again("server"), again("mariadb.service"), again("WEB"), again("--now"),
		{Service: "web"}, {Service: "web", Reason: "two\nlines"},
	} {
		if _, err := s.restartService(context.Background(), in, "admin"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if _, err := s.restartService(context.Background(), again("web"), ""); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
	delete(f.states, "email")
	if _, err := s.restartService(context.Background(), again("email"), "admin"); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	rows, err := s.serviceEvents()
	if err != nil || len(rows) != 0 || len(f.ran) != 0 {
		t.Fatalf("%v %v %v", rows, f.ran, err)
	}
}

func TestRestartServiceLeavesOtherWorkAlone(t *testing.T) {
	s, f, u := servicesStore(t)
	busy := func(service, by string, overridable bool) {
		t.Helper()
		f.ran = nil
		var e *ServiceBusyError
		if _, err := s.restartService(context.Background(), again(service), "admin"); !errors.As(err, &e) || e.By != by || e.Overridable() != overridable || !validServiceBusy(e.By) || len(f.ran) != 0 {
			t.Fatalf("%s: %v %v", service, err, f.ran)
		}
		in := again(service)
		in.EvenIfBusy = true
		_, err := s.restartService(context.Background(), in, "admin")
		if overridable && (err != nil || len(f.ran) != 1) || !overridable && (!errors.As(err, &e) || len(f.ran) != 0) {
			t.Fatalf("%s anyway: %v %v", service, err, f.ran)
		}
	}
	s.backupMu.Lock()
	busy("database", "backup", true)
	s.backupMu.Unlock()
	s.mu.Lock()
	s.installing = map[string]bool{"0123456789abcdef0123456789abcdef": true}
	s.mu.Unlock()
	busy("database", "website", true)
	if !s.backupMu.TryLock() {
		t.Fatal("the backups' lock is still held")
	}
	s.backupMu.Unlock()
	s.mu.Lock()
	clear(s.installing)
	s.mu.Unlock()
	s.emailMu.Lock()
	busy("email", "email", true)
	s.emailMu.Unlock()
	live := s.copies.begin(context.Background(), "0123456789abcdef0123456789abcdef", "info")
	busy("email", "mail_copy", true)
	s.copies.finish(live)
	s.dnsMu.Lock()
	busy("dns", "dns", true)
	s.dnsMu.Unlock()
	u.running = true
	busy("cron", "update", false)
	u.running = false
	s.servicesRun.Lock()
	busy("cron", "restart", false)
	s.servicesRun.Unlock()
}

// While a service is away nothing of this broker's starts that needs it.
func TestRestartServiceHoldsItsOwnWork(t *testing.T) {
	s, f, _ := servicesStore(t)
	for service, lock := range map[string]*sync.Mutex{"web": &s.mu, "database": &s.backupMu, "email": &s.emailMu, "dns": &s.dnsMu} {
		held := false
		f.during = func() {
			if held = !lock.TryLock(); !held {
				lock.Unlock()
			}
		}
		if _, err := s.restartService(context.Background(), again(service), "admin"); err != nil || !held {
			t.Errorf("%s: held %v, %v", service, held, err)
		}
	}
}

func TestRestartServiceSaysWhatFailed(t *testing.T) {
	s, f, _ := servicesStore(t)
	f.fail = &ServiceRestartError{Step: "restart", Detail: "Job for pdns.service failed.\nSee \"systemctl status\"."}
	var failed *ServiceRestartError
	if _, err := s.restartService(context.Background(), again("dns"), "admin"); !errors.As(err, &failed) || failed.Step != "restart" {
		t.Fatal(err)
	}
	rows, err := s.serviceEvents()
	if err != nil || len(rows) != 2 || rows[1].Status != "failed" || rows[1].Detail != `Job for pdns.service failed. See "systemctl status".` {
		t.Fatalf("%+v %v", rows, err)
	}
	// A web server that runs is not touched when its settings have an error;
	// one that is stopped has nothing to lose.
	f.fail, f.ran = nil, nil
	f.webFail = &ServiceRestartError{Step: "config", Detail: "line 3"}
	if _, err = s.restartService(context.Background(), again("web"), "admin"); !errors.As(err, &failed) || failed.Step != "config" || !slices.Equal(f.ran, []string{"test"}) {
		t.Fatalf("%v %v", f.ran, err)
	}
	f.ran = nil
	f.states["web"] = unitState{id: "lshttpd.service", present: true, state: "failed"}
	if _, err = s.restartService(context.Background(), again("web"), "admin"); err != nil || !slices.Equal(f.ran, []string{"lsws.service"}) {
		t.Fatalf("%v %v", f.ran, err)
	}
	// A restart that could not run at all is said to have failed too.
	f.fail = ErrUnavailable
	if _, err = s.restartService(context.Background(), again("cron"), "admin"); !errors.As(err, &failed) || failed.Detail == "" {
		t.Fatal(err)
	}
}

func TestServiceJournalKeepsTheNewestRows(t *testing.T) {
	s, _, _ := servicesStore(t)
	for range maxServiceEvents/2 + 3 {
		if _, err := s.restartService(context.Background(), again("cron"), "admin"); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.serviceEvents()
	if err != nil || len(rows) != maxServiceEvents || rows[0].Sequence != 7 {
		t.Fatalf("%d rows from %d: %v", len(rows), rows[0].Sequence, err)
	}
	got, err := s.hostServicesNow(context.Background())
	if err != nil || len(got.Recent) != recentServiceEvents || got.Recent[len(got.Recent)-1].Sequence != rows[len(rows)-1].Sequence {
		t.Fatalf("%d %v", len(got.Recent), err)
	}
}

func TestServiceLogIsBoundedAndPlain(t *testing.T) {
	s, f, _ := servicesStore(t)
	for range maxServiceLogLines + 1 {
		f.logs = append(f.logs, ServiceLogLine{Text: "line"})
	}
	f.logs[maxServiceLogLines] = ServiceLogLine{Level: "error", Program: "pdns\x07", Text: "a\x1b[31m\tb\xff " + strings.Repeat("ے", maxServiceLogText)}
	got, err := s.serviceLog(context.Background(), "dns", false)
	if err != nil || !got.More || len(got.Lines) != maxServiceLogLines || !validServiceLogAnswer(got, "dns", false) || validServiceLogAnswer(got, "web", false) {
		t.Fatalf("%d %v %v", len(got.Lines), got.More, err)
	}
	last := got.Lines[maxServiceLogLines-1]
	if last.Program != "pdns" || !strings.HasPrefix(last.Text, "a[31m b\uFFFD ے") || !strings.HasSuffix(last.Text, "ے…") || len(last.Text) > maxServiceLogText {
		t.Fatalf("%q %q", last.Program, last.Text)
	}
	f.logs = nil
	if got, err = s.serviceLog(context.Background(), serverLog, true); err != nil || got.Lines == nil || got.More {
		t.Fatalf("%+v %v", got, err)
	}
	for _, c := range []struct {
		service  string
		problems bool
	}{{serverLog, false}, {"", true}, {"pdns.service", false}, {"../web", false}} {
		if _, err = s.serviceLog(context.Background(), c.service, c.problems); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestServicesRoutes(t *testing.T) {
	s, f, _ := servicesStore(t)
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
	rec := call("GET", "/v1/services", "")
	var now HostServices
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &now) != nil || !validHostServices(now) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	f.logs = []ServiceLogLine{{Text: "ready"}}
	for path, code := range map[string]int{
		"/v1/services/web/log": 200, "/v1/services/web/problems": 200, "/v1/services/server/problems": 200,
		"/v1/services/server/log": 400, "/v1/services/nginx/log": 400, "/v1/services/restart": 404, "/v1/services/web": 404, "/v1/services/WEB/log": 404,
	} {
		if rec = call("GET", path, ""); rec.Code != code {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	for _, body := range []string{
		`{"input":{"service":"lsws.service","reason":"Test"},"actor":"admin"}`,
		`{"input":{"service":"web","reason":"Test","unit":"x.service"},"actor":"admin"}`,
		`{"input":{"service":"web"},"actor":"admin"}`,
		`{"input":{"service":"web","reason":"Test"}}`,
		`{"input":{"service":["web"],"reason":"Test"},"actor":"admin"}`,
	} {
		if rec = call("POST", "/v1/services/restart", body); rec.Code != 400 {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if len(f.ran) != 0 {
		t.Fatalf("ran: %v", f.ran)
	}
	if rec = call("POST", "/v1/services/restart", `{"input":{"service":"cron","reason":"Test"},"actor":"admin"}`); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &now) != nil || len(now.Recent) != 2 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	s.backupMu.Lock()
	rec = call("POST", "/v1/services/restart", `{"input":{"service":"database","reason":"Test"},"actor":"admin"}`)
	s.backupMu.Unlock()
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"detail":"backup","error":"service_busy"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	f.fail = &ServiceRestartError{Step: "after", Detail: "It stopped again."}
	rec = call("POST", "/v1/services/restart", `{"input":{"service":"cron","reason":"Test"},"actor":"admin"}`)
	var failure struct{ Error, Step, Detail string }
	if rec.Code != 422 || json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure.Error != "service_failed" || failure.Step != "after" || failure.Detail != "It stopped again." {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
