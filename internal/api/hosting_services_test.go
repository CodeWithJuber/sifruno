package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

// The broker fake's services: what the server has, a restart's or a log's
// answer, and each restart and log asked for.
var (
	hostingServicesNow  hostaccounts.HostServices
	hostingServicesErr  error
	hostingServicesLog  hostaccounts.ServiceLog
	hostingServicesRuns []string
)

func (b *sitesBroker) HostServices(context.Context) (hostaccounts.HostServices, error) {
	return hostingServicesNow, hostingServicesErr
}

func (b *sitesBroker) RestartService(_ context.Context, in hostaccounts.RestartServiceInput, actor string) (hostaccounts.HostServices, error) {
	word := in.Service + " " + in.Reason + " " + actor
	if in.EvenIfBusy {
		word += " even if busy"
	}
	hostingServicesRuns = append(hostingServicesRuns, word)
	return hostingServicesNow, hostingServicesErr
}

func (b *sitesBroker) ServiceLog(_ context.Context, service string, problems bool) (hostaccounts.ServiceLog, error) {
	hostingServicesRuns = append(hostingServicesRuns, service)
	out := hostingServicesLog
	out.Service, out.Problems = service, problems
	return out, hostingServicesErr
}

func hostingServicesFixture(t *testing.T) (siteFixture, Website) {
	t.Helper()
	f, _, _, _, site := actionsFixture(t)
	at := time.Date(2027, 1, 1, 6, 0, 0, 0, time.UTC)
	hostingServicesNow = hostaccounts.HostServices{
		Items: []hostaccounts.HostService{{ID: "web", Unit: "lshttpd.service", State: "running", Since: at, Restart: true}, {ID: "ssh", Unit: "sshd.service", State: "stopped"}},
		Recent: []hostaccounts.ServiceEvent{
			{Sequence: 1, OperationID: "a", Service: "web", Status: "requested", Actor: "one", RecordedAt: at},
			{Sequence: 2, OperationID: "a", Service: "web", Status: "failed", Actor: "one", RecordedAt: at.Add(time.Second)},
			{Sequence: 3, OperationID: "b", Service: "web", Status: "requested", Actor: "two", RecordedAt: at.Add(time.Minute)},
		},
	}
	hostingServicesErr, hostingServicesRuns = nil, nil
	hostingServicesLog = hostaccounts.ServiceLog{More: true, Lines: []hostaccounts.ServiceLogLine{{At: at, Level: "error", Text: "line"}, {Text: "more"}}}
	return f, site
}

func TestHostingServicesRestartAndLog(t *testing.T) {
	f, _ := hostingServicesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", hostingServicesPath, nil, cookie, "")
	var got HostingServicesReport
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Items) != 2 || got.Items[0].Unit != "lshttpd.service" || !got.Items[0].Restart || got.Items[1].Restart {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// One line for each restart, the newest first, and nobody's name.
	if len(got.Recent) != 2 || got.Recent[0].Result != "running" || got.Recent[1].Result != "failed" || strings.Contains(w.Body.String(), "one") {
		t.Fatalf("%s", w.Body)
	}
	for _, body := range []map[string]any{{}, {"even_if_busy": true}} {
		if w = websiteRequest(f.handler, "POST", hostingServicesPath+"/web/restart", body, cookie, csrf); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if len(hostingServicesRuns) != 2 || !strings.HasPrefix(hostingServicesRuns[0], "web "+hostingServiceReason+" local-operator") || strings.Contains(hostingServicesRuns[0], "busy") || !strings.HasSuffix(hostingServicesRuns[1], "even if busy") {
		t.Fatalf("%q", hostingServicesRuns)
	}
	w = websiteRequest(f.handler, "GET", hostingServicesPath+"/web/log", nil, cookie, "")
	var log HostingServiceLog
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &log) != nil || log.Problems || !log.More || len(log.Lines) != 2 || log.Lines[0].Level != "error" || strings.Count(w.Body.String(), `"at"`) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, path := range []string{"/web/log?problems=true", "/server/log"} {
		if w = websiteRequest(f.handler, "GET", hostingServicesPath+path, nil, cookie, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"problems":true`) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
}

func TestHostingServicesAreForAdminsOnly(t *testing.T) {
	f, site := hostingServicesFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	type call struct{ method, path string }
	calls := []call{{"GET", ""}, {"GET", "/web/log"}, {"GET", "/server/log?problems=true"}, {"POST", "/web/restart"}}
	for _, c := range calls {
		var body any
		if c.method == "POST" {
			body = map[string]any{}
		}
		if w := websiteRequest(f.handler, c.method, hostingServicesPath+c.path, body, nil, ""); w.Code != 401 {
			t.Errorf("nobody %v: %d %s", c, w.Code, w.Body)
		}
		if w := websiteRequest(f.handler, c.method, hostingServicesPath+c.path, body, cookie, csrf); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Errorf("customer %v: %d %s", c, w.Code, w.Body)
		}
		r := httptest.NewRequest(c.method, "http://127.0.0.1:8080"+hostingServicesPath+c.path, nil)
		r.RemoteAddr = "127.0.0.1:14000"
		r.Header.Set("Authorization", "Bearer "+strings.Repeat("a", 40))
		w := httptest.NewRecorder()
		if f.handler.ServeHTTP(w, r); w.Code != 401 && w.Code != 403 {
			t.Errorf("token %v: %d %s", c, w.Code, w.Body)
		}
	}
	if slices.ContainsFunc(tokenAreas, func(area string) bool { return strings.HasPrefix(hostingServicesPath+"/", area+"/") }) {
		t.Error("an API token reaches the services' logs")
	}
	// A change needs the page's own origin, CSRF and its one field.
	if w := websiteRequest(f.handler, "POST", hostingServicesPath+"/web/restart", map[string]any{}, adminCookie, ""); w.Code != 403 {
		t.Errorf("no CSRF: %d %s", w.Code, w.Body)
	}
	for _, body := range []any{map[string]any{"even_if_busy": "yes"}, map[string]any{"unit": "sshd.service"}, map[string]any{"Even_If_Busy": true}, []any{}} {
		if w := websiteRequest(f.handler, "POST", hostingServicesPath+"/web/restart", body, adminCookie, adminCSRF); w.Code != 422 && w.Code != 400 {
			t.Errorf("%v: %d %s", body, w.Code, w.Body)
		}
	}
	for _, path := range []string{"/web", "/web/stop", "/WEB/restart", "/web.service/restart", "/web/restart/x"} {
		if w := websiteRequest(f.handler, "POST", hostingServicesPath+path, map[string]any{}, adminCookie, adminCSRF); w.Code < 400 {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if len(hostingServicesRuns) != 0 {
		t.Fatalf("ran %q", hostingServicesRuns)
	}
}

func TestHostingServiceProblemsInWords(t *testing.T) {
	f, _ := hostingServicesFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	for _, c := range []struct {
		err                     error
		code                    int
		detail, technical, word string
	}{
		{&hostaccounts.ServiceBusyError{By: "backup"}, 409, "restart all the same", "", "service_busy"},
		{&hostaccounts.ServiceBusyError{By: "mail_copy"}, 409, "Old mail is being copied", "", "service_busy"},
		{&hostaccounts.ServiceBusyError{By: "update"}, 409, "Sifruno is being updated", "", ""},
		{&hostaccounts.ServiceBusyError{By: "restart"}, 409, "one restarts at a time", "", ""},
		{&hostaccounts.ServiceRestartError{Step: "config", Detail: "line 3"}, 422, "Websites go on working as they were", "line 3", ""},
		{&hostaccounts.ServiceRestartError{Step: "restart", Detail: "Job failed"}, 422, "The web server did not start again", "Job failed", ""},
		{&hostaccounts.ServiceRestartError{Step: "after", Detail: "It ended"}, 422, "stopped again within seconds", "It ended", ""},
		{&hostaccounts.ServiceRestartError{Step: "kept", Detail: "process 7"}, 422, "still runs with the process it had", "process 7", ""},
		{hostaccounts.ErrNotFound, 404, "no such service", "", ""},
		{hostaccounts.ErrUnavailable, 503, "cannot tell whether the service was restarted", "account service:", ""},
	} {
		hostingServicesErr = c.err
		w := websiteRequest(f.handler, "POST", hostingServicesPath+"/web/restart", map[string]any{}, cookie, csrf)
		if w.Code != c.code || !strings.Contains(problemDetail(t, w), c.detail) || !strings.Contains(w.Body.String(), c.technical) || problem(w) != c.word {
			t.Errorf("%v: %d %s", c.err, w.Code, w.Body)
		}
	}
	hostingServicesErr = errors.New("gone")
	for path, words := range map[string]string{"": "sifruno-broker service", "/web/log": "the log is not where this service writes it"} {
		if w := websiteRequest(f.handler, "GET", hostingServicesPath+path, nil, cookie, ""); w.Code != 503 || !strings.Contains(problemDetail(t, w), words) {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	hostingServicesErr = hostaccounts.ErrInvalid
	if w := websiteRequest(f.handler, "GET", hostingServicesPath+"/nginx/log", nil, cookie, ""); w.Code != 404 {
		t.Errorf("unknown: %d %s", w.Code, w.Body)
	}
	// A panel without the Panel helper says so, and not that it is silent.
	f.handler = New(Options{Operator: f.manager, Accounts: hostaccounts.NewClient(""), AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	if w := websiteRequest(f.handler, "GET", hostingServicesPath, nil, cookie, ""); w.Code != 503 || !strings.Contains(problemDetail(t, w), "does not run with the Panel helper here") {
		t.Errorf("no helper: %d %s", w.Code, w.Body)
	}
}
