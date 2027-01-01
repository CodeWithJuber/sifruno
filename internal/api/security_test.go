package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

// The broker fake's firewall and sign-in blocking: the state it answers, an
// error, and each change asked for.
var (
	securityNow  hostaccounts.SecurityState
	securityErr  error
	securityRuns []string
)

func (b *sitesBroker) SecurityState(context.Context) (hostaccounts.SecurityState, error) {
	return securityNow, securityErr
}

func (b *sitesBroker) InstallSecurity(_ context.Context, actor string) (hostaccounts.SecurityState, error) {
	securityRuns = append(securityRuns, "install "+actor)
	return securityNow, securityErr
}

func (b *sitesBroker) SetSigninBlocking(_ context.Context, in hostaccounts.SigninBlockingInput, actor string) (hostaccounts.SecurityState, error) {
	word := "off"
	if in.On {
		word = "on"
	}
	securityRuns = append(securityRuns, "blocking "+word+" from "+in.AdminAddress+" "+actor)
	return securityNow, securityErr
}

func (b *sitesBroker) Unblock(_ context.Context, in hostaccounts.UnblockInput, actor string) (hostaccounts.SecurityState, error) {
	securityRuns = append(securityRuns, "unblock "+in.Address+" "+in.Service+" "+actor)
	return securityNow, securityErr
}

func (b *sitesBroker) SetNeverBlock(_ context.Context, in hostaccounts.NeverBlockInput, actor string) (hostaccounts.SecurityState, error) {
	securityRuns = append(securityRuns, "never "+strings.Join(in.Addresses, ",")+" "+actor)
	return securityNow, securityErr
}

func (b *sitesBroker) StartFirewall(_ context.Context, actor string) (hostaccounts.SecurityState, error) {
	securityRuns = append(securityRuns, "firewall "+actor)
	return securityNow, securityErr
}

func securityFixture(t *testing.T) (siteFixture, Website) {
	t.Helper()
	f, _, _, _, site := actionsFixture(t)
	at := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	securityNow = hostaccounts.SecurityState{
		Firewall: hostaccounts.FirewallState{Installed: true, Running: true, Zone: "public", Services: []string{"http", "https", "ssh"}, Ports: []string{"8443/tcp"},
			Zones: []hostaccounts.FirewallZone{{Name: "public", Default: true, Services: []string{"http", "https", "ssh"}, Ports: []string{"8443/tcp"}}, {Name: "internal", Services: []string{"ssh"}, Ports: []string{}}}},
		Blocking: hostaccounts.SigninBlocking{Installed: true, Running: true, On: true, Jails: []string{"sifruno-sshd"}, Services: []string{"ssh", "panel"}, MaxRetry: 5, FindTimeMinutes: 10, BanTimeMinutes: 60},
		Blocked:  []hostaccounts.BlockedAddress{{Address: "198.51.100.7", Service: "ssh", Jail: "sifruno-sshd", Since: at, Until: at.Add(time.Hour)}}, BlockedTotal: 1200,
		NeverBlock: []string{"203.0.113.0/24"}, ServerAddresses: []string{"192.0.2.1"}, SSHPorts: []int{22}, Opens: []string{"http", "https", "22/tcp"},
		Install: hostaccounts.SecurityInstall{State: "installed", OperationID: strings.Repeat("a", 32), Actor: "admin:quinn", StartedAt: at, EndedAt: at.Add(time.Minute)},
	}
	securityErr, securityRuns = nil, nil
	return f, site
}

func TestSecurityPageAndChanges(t *testing.T) {
	f, _ := securityFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", securityPath, nil, cookie, "")
	var got SecurityReport
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.YourAddress != "127.0.0.1" || !got.YourAddressSafe || len(got.Blocked) != 1 || got.BlockedTotal != 1200 || got.Blocked[0].Jail != "sifruno-sshd" ||
		len(got.Firewall.Zones) != 2 || got.Firewall.Zones[1].Name != "internal" || got.Firewall.Zones[1].Ports == nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// Who installed is in the Panel helper's record, not on the page.
	if strings.Contains(w.Body.String(), "quinn") || strings.Contains(w.Body.String(), "operation_id") {
		t.Fatalf("%s", w.Body)
	}
	for path, body := range map[string]any{
		"/install":         map[string]any{},
		"/signin-blocking": map[string]any{"on": true},
		"/unblock":         map[string]any{"address": "198.51.100.7", "service": "ssh"},
		"/never-block":     map[string]any{"addresses": []string{"203.0.113.0/24", "192.0.2.9"}},
		"/firewall/start":  map[string]any{},
	} {
		if w = websiteRequest(f.handler, "POST", securityPath+path, body, cookie, csrf); w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	slices.Sort(securityRuns)
	want := []string{"blocking on from 127.0.0.1 local-operator", "firewall local-operator", "install local-operator", "never 203.0.113.0/24,192.0.2.9 local-operator", "unblock 198.51.100.7 ssh local-operator"}
	if !slices.Equal(securityRuns, want) {
		t.Fatalf("%q", securityRuns)
	}
}

func TestSecurityRefusalsSayWhatToDo(t *testing.T) {
	f, _ := securityFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	for reason, code := range map[string]string{
		"not_installed": "security_not_installed", "firewall_off": "firewall_off", "firewall_on": "firewall_on", "ssh_port_unknown": "ssh_port_unknown", "busy": "security_busy",
	} {
		securityErr = &hostaccounts.SecurityRefusedError{Reason: reason}
		w := websiteRequest(f.handler, "POST", securityPath+"/firewall/start", map[string]any{}, cookie, csrf)
		if w.Code != 409 || problem(w) != code {
			t.Errorf("%s: %d %s", reason, w.Code, w.Body)
		}
	}
	securityErr = &hostaccounts.SecurityFailedError{Step: "verify", Detail: "firewalld started without letting SSH in, so it was stopped again."}
	if w := websiteRequest(f.handler, "POST", securityPath+"/firewall/start", map[string]any{}, cookie, csrf); w.Code != 422 || problem(w) != "firewall_stopped" || !strings.Contains(w.Body.String(), "The server is as it was") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	securityErr = &hostaccounts.SecurityFailedError{Step: "rollback", Detail: "firewalld started without letting SSH in through zone work, and systemctl could not stop it again."}
	if w := websiteRequest(f.handler, "POST", securityPath+"/firewall/start", map[string]any{}, cookie, csrf); w.Code != 500 || problem(w) != "firewall_left_running" ||
		strings.Contains(w.Body.String(), "stopped it again") || !strings.Contains(w.Body.String(), "systemctl disable --now firewalld.service") || !strings.Contains(w.Body.String(), "zone work") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	securityErr = &hostaccounts.SecurityFailedError{Step: "firewall", Detail: "Job for firewalld.service failed."}
	if w := websiteRequest(f.handler, "POST", securityPath+"/firewall/start", map[string]any{}, cookie, csrf); w.Code != 422 || problem(w) != "firewall_not_started" || !strings.Contains(w.Body.String(), "firewalld could not start") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	securityErr = hostaccounts.ErrNotFound
	if w := websiteRequest(f.handler, "POST", securityPath+"/unblock", map[string]any{"address": "198.51.100.8", "service": "ssh"}, cookie, csrf); w.Code != 404 || problem(w) != "not_blocked" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	securityErr = hostaccounts.ErrInvalid
	if w := websiteRequest(f.handler, "POST", securityPath+"/never-block", map[string]any{"addresses": []string{"2001:db8::1"}}, cookie, csrf); w.Code != 422 || problem(w) != "invalid_address" || !strings.Contains(w.Body.String(), "IPv6") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	securityErr = hostaccounts.ErrUnavailable
	if w := websiteRequest(f.handler, "GET", securityPath, nil, cookie, ""); w.Code != 503 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestSecurityIsForAdminsOnly(t *testing.T) {
	f, site := securityFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	type call struct {
		method, path string
		body         any
	}
	calls := []call{
		{"GET", "", nil}, {"POST", "/install", map[string]any{}}, {"POST", "/signin-blocking", map[string]any{"on": false}},
		{"POST", "/unblock", map[string]any{"address": "198.51.100.7", "service": "ssh"}}, {"POST", "/never-block", map[string]any{"addresses": []string{}}},
		{"POST", "/firewall/start", map[string]any{}},
	}
	for _, c := range calls {
		if w := websiteRequest(f.handler, c.method, securityPath+c.path, c.body, nil, ""); w.Code != 401 {
			t.Errorf("nobody %v: %d %s", c, w.Code, w.Body)
		}
		if w := websiteRequest(f.handler, c.method, securityPath+c.path, c.body, cookie, csrf); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Errorf("customer %v: %d %s", c, w.Code, w.Body)
		}
		r := httptest.NewRequest(c.method, "http://127.0.0.1:8080"+securityPath+c.path, nil)
		r.RemoteAddr = "127.0.0.1:14000"
		r.Header.Set("Authorization", "Bearer "+strings.Repeat("a", 40))
		w := httptest.NewRecorder()
		if f.handler.ServeHTTP(w, r); w.Code != 401 && w.Code != 403 {
			t.Errorf("token %v: %d %s", c, w.Code, w.Body)
		}
	}
	if slices.ContainsFunc(tokenAreas, func(area string) bool { return strings.HasPrefix(securityPath+"/", area+"/") }) {
		t.Error("an API token reaches the firewall")
	}
	if w := websiteRequest(f.handler, "POST", securityPath+"/firewall/start", map[string]any{}, adminCookie, ""); w.Code != 403 {
		t.Errorf("no CSRF: %d %s", w.Code, w.Body)
	}
	for path, body := range map[string]any{
		"/signin-blocking": map[string]any{"on": "yes"},
		"/unblock":         map[string]any{"address": "198.51.100.7", "service": "ssh", "jail": "sifruno-sshd"},
		"/never-block":     map[string]any{"addresses": "192.0.2.9"},
		"/firewall/start":  map[string]any{"ports": []string{"1/tcp"}},
		"/install":         map[string]any{"packages": []string{"nmap"}},
	} {
		if w := websiteRequest(f.handler, "POST", securityPath+path, body, adminCookie, adminCSRF); w.Code != 422 && w.Code != 400 {
			t.Errorf("%s %v: %d %s", path, body, w.Code, w.Body)
		}
	}
	for _, path := range []string{"", "/firewall/stop", "/firewall", "/unblock/x", "/jails"} {
		if w := websiteRequest(f.handler, "POST", securityPath+path, map[string]any{}, adminCookie, adminCSRF); w.Code < 400 {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if len(securityRuns) != 0 {
		t.Fatalf("ran %q", securityRuns)
	}
}
