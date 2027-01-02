package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// requestTime is how long a request has in the broker unless its route says
// otherwise. It is over before the 45 seconds that the client waits (client.go)
// and the listener writes (broker_linux.go), or ErrBusy would come too late for
// anybody to read it.
const requestTime = 43 * time.Second

func handler(s *store) http.Handler { return handlerWithWebPreview(s, nil) }

func handlerWithWebPreview(s *store, preview WebPreviewService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != "unix" || r.URL.RawQuery != "" || r.Header.Get("Origin") != "" {
			writeError(w, ErrInvalid)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), requestTime)
		defer cancel()
		switch {
		case fileRoutePattern.MatchString(r.URL.Path):
			// The file manager's routes (files_http.go), first because
			// ".../files/delete" also ends like an account delete. Each runs
			// the file helper as the account's user, on its own limit.
			serveFiles(w, r, s)
		case terminalRoutePattern.MatchString(r.URL.Path):
			// A terminal in a website (terminal_http.go), which takes the
			// connection over and ends with it.
			serveTerminalRoute(w, r, s)
		case exportRoute(r.URL.Path):
			// A website as a cPanel backup file (http_export.go), before the
			// account routes for the same reason: ".../export/delete".
			serveExport(ctx, w, r, s)
		case migrateRoute(r.URL.Path):
			// Migration (http_migrate.go): reading a cPanel server and
			// copying one of its accounts here.
			serveMigrate(ctx, w, r, s)
		case firewallRoute(r.URL.Path):
			// The web application firewall (http_firewall.go), before the
			// account routes: ".../firewall" would be taken for an action.
			serveFirewall(ctx, w, r, s)
		case servicesRoute(r.URL.Path):
			// The services websites run on (http_services.go): what they do
			// now, one of them started again, the end of a log.
			serveServices(ctx, w, r, s)
		case securityRoute(r.URL.Path):
			// Firewall and sign-in blocking (http_security.go).
			serveSecurity(ctx, w, r, s)
		case mailQueueRoute(r.URL.Path):
			// The messages that wait to leave the server (http_mailqueue.go).
			serveMailQueue(ctx, w, r, s)
		case malwareRoute(r.URL.Path):
			// Malware scanning (http_malware.go): ClamAV's install, a
			// website's scans and its quarantine.
			serveMalware(ctx, w, r, s)
		case r.Method == "GET" && r.URL.Path == "/v1/web-preview":
			if r.URL.ForceQuery || r.URL.RawPath != "" {
				writeError(w, ErrInvalid)
				return
			}
			if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
				writeError(w, ErrInvalid)
				return
			}
			if r.Body != nil {
				var one [1]byte
				n, err := r.Body.Read(one[:])
				if n != 0 || err != io.EOF {
					writeError(w, ErrInvalid)
					return
				}
			}
			if preview == nil {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := preview.Preview(ctx)
			if err != nil {
				writeError(w, err)
				return
			}
			if ctx.Err() != nil || !validWebPreview(result) {
				writeError(w, ErrUnavailable)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "GET" && r.URL.Path == "/v1/capability":
			if r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			cap, err := s.capability(ctx)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(cap)
		case r.Method == "GET" && r.URL.Path == "/v1/accounts":
			if r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			items, err := s.list(ctx)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(struct {
				Items []Account `json:"items"`
			}{items})
		case r.Method == "POST" && r.URL.Path == "/v1/accounts":
			var in struct {
				Input CreateInput `json:"input"`
				Actor string      `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"username", "domain", "plan", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// The slice limits, the systemd reload and the user's creation
			// run on their own limit, not this request's.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			item, err := s.create(ctx, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(item)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/state"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/state")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input StateInput `json:"input"`
				Actor string     `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"state", "expected_revision", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// For an account with a live site the change runs the web apply,
			// on its own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			item, err := s.setState(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(item)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/plan"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/plan")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input PlanInput `json:"input"`
				Actor string    `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"plan", "limits", "expected_revision", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// New limits for an account with a live site run the web apply, on
			// its own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			item, err := s.setPlan(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(item)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/ssh-keys"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/ssh-keys")
			if !idPattern.MatchString(id) || r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			result, err := s.sshKeys(ctx, id)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/ssh-keys"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/ssh-keys")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input SSHKeysInput `json:"input"`
				Actor string       `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"keys", "expected_revision", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			result, err := s.setSSHKeys(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/web"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/web")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input WebInput `json:"input"`
				Actor string   `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"php_version", "quota_mib", "expected_revision", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// The apply can take minutes on a busy host, longer than the
			// server's default write deadline; it runs on its own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.setWeb(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/certificate"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/certificate")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input CertificateInput `json:"input"`
				Actor string           `json:"actor"`
			}
			// Two PEMs of up to 64 KiB do not fit the usual request bound.
			if decodeBodyWithin(w, r, &in, []string{"expected_revision", "cert_pem", "key_pem", "reason"}, maxCertificateRequestBytes) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// The install runs the web apply, on its own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.setCertificate(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/domains"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/domains")
			if !idPattern.MatchString(id) || r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			result, err := s.siteDomains(ctx, id)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/access-rules"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/access-rules")
			if !idPattern.MatchString(id) || r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			result, err := s.siteAccessRules(ctx, id)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/domains"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/domains")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input SiteDomainsInput `json:"input"`
				Actor string           `json:"actor"`
			}
			// Up to 100 redirects do not fit the usual request bound. Both
			// lists are required: a list left out would remove them all.
			if decodeBodyWithin(w, r, &in, []string{"aliases", "redirects", "expected_revision", "reason"}, maxSiteDomainsRequestBytes) != nil || in.Input.Aliases == nil || in.Input.Redirects == nil {
				writeError(w, ErrInvalid)
				return
			}
			// The change runs the web apply, on its own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.setSiteDomains(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/always-https"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/always-https")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input AlwaysHTTPSInput `json:"input"`
				Actor string           `json:"actor"`
			}
			// The setting is required: left out, it would read as off.
			if decodeBody(w, r, &in, []string{"always_https", "expected_revision", "reason"}) != nil || in.Input.AlwaysHTTPS == nil {
				writeError(w, ErrInvalid)
				return
			}
			// The change runs the web apply, on its own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.setAlwaysHTTPS(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/temporary-https"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/temporary-https")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input TemporaryHTTPSInput `json:"input"`
				Actor string              `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// The change runs the web apply, on its own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.setTemporaryHTTPS(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/php-settings"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/php-settings")
			if !idPattern.MatchString(id) || r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			result, err := s.phpSettings(ctx, id)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/php-settings"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/php-settings")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input PHPSettingsInput `json:"input"`
				Actor string           `json:"actor"`
			}
			// The list is required: left out, it would clear them all.
			if decodeBody(w, r, &in, []string{"settings", "expected_revision", "reason"}) != nil || in.Input.Settings == nil {
				writeError(w, ErrInvalid)
				return
			}
			// The change runs the web apply, on its own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.setPHPSettings(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/protection"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/protection")
			if !idPattern.MatchString(id) || r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			result, err := s.protection(ctx, id)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/protection"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/protection")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input ProtectionInput `json:"input"`
				Actor string          `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"change", "folder", "user", "password", "address", "note", "expected_revision", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// The change runs the web apply, on its own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.changeProtection(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/wordpress"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/wordpress")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input WordPressInput `json:"input"`
				Actor string         `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision", "https", "title", "admin_user", "admin_email", "admin_password", "db_name", "db_user", "db_password"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// An install takes minutes, longer than the server's default
			// write deadline; it runs on its own limit, not this request's.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(wordpressTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.installWordPress(ctx, id, in.Input, in.Actor)
			var failed *InstallError
			if errors.As(err, &failed) {
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(struct {
					Error     string `json:"error"`
					Step      string `json:"step"`
					Detail    string `json:"detail"`
					Installed bool   `json:"wordpress_installed"`
				}{"install_failed", failed.Step, failed.Detail, failed.Installed})
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/app"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/app")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input AppInput `json:"input"`
				Actor string   `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision", "app", "https", "title", "admin_user", "admin_email", "admin_password", "db_name", "db_user", "db_password"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(appTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.installApp(ctx, id, in.Input, in.Actor)
			var failed *InstallError
			if errors.As(err, &failed) {
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(struct {
					Error  string `json:"error"`
					Step   string `json:"step"`
					Detail string `json:"detail"`
				}{"install_failed", failed.Step, failed.Detail})
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case emailRoutePattern.MatchString(r.URL.Path):
			serveEmail(ctx, w, r, s)
		case mailSettingsPattern.MatchString(r.URL.Path):
			serveMailSettings(ctx, w, r, s)
		case wordPressCopyRoutePattern.MatchString(r.URL.Path):
			// A test copy of a WordPress (http_wordpress_copy.go), on the
			// request's own context: it ends with its caller.
			serveWordPressCopy(w, r, s)
		case wordPressLiveRoutePattern.MatchString(r.URL.Path):
			// That copy put live (http_wordpress_live.go), the same way.
			serveWordPressLive(w, r, s)
		case containerRoutePattern.MatchString(r.URL.Path):
			serveContainer(ctx, w, r, s)
		case mailMovePattern.MatchString(r.URL.Path):
			serveMailMove(ctx, w, r, s)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/dns"):
			// The account's zone (dns.go): PowerDNS's answer, typed.
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/dns")
			if !idPattern.MatchString(id) || r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			zone, err := s.dnsZone(ctx, id)
			if err != nil {
				writeError(w, err)
				return
			}
			encodeDNS(w, zone)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/dns/enable"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/dns/enable")
			var in struct {
				Input EnableDNSInput `json:"input"`
				Actor string         `json:"actor"`
			}
			if !idPattern.MatchString(id) || decodeBody(w, r, &in, []string{"expected_revision", "nameservers", "address", "panel_hosts"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			zone, err := s.enableDNS(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			encodeDNS(w, zone)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/dns/records"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/dns/records")
			var in struct {
				Input DNSRecordsInput `json:"input"`
				Actor string          `json:"actor"`
			}
			if !idPattern.MatchString(id) || decodeBodyWithin(w, r, &in, []string{"expected_revision", "expected_serial", "name", "type", "ttl", "values", "customer", "panel_hosts", "nameservers", "address"}, maxDNSRecordsRequestBytes) != nil {
				writeError(w, ErrInvalid)
				return
			}
			zone, err := s.setDNSRecords(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			encodeDNS(w, zone)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/dns/nameservers"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/dns/nameservers")
			var in struct {
				Input DNSNameserversInput `json:"input"`
				Actor string              `json:"actor"`
			}
			if !idPattern.MatchString(id) || decodeBody(w, r, &in, []string{"expected_revision", "expected_serial", "nameservers", "address"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			zone, err := s.setDNSNameservers(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			encodeDNS(w, zone)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/dns/sign"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/dns/sign")
			var in struct {
				Input SignDNSInput `json:"input"`
				Actor string       `json:"actor"`
			}
			if !idPattern.MatchString(id) || decodeBody(w, r, &in, []string{"expected_revision", "expected_serial"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			zone, err := s.signDNS(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			encodeDNS(w, zone)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/dns/unsign"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/dns/unsign")
			var in struct {
				Input UnsignDNSInput `json:"input"`
				Actor string         `json:"actor"`
			}
			if !idPattern.MatchString(id) || decodeBody(w, r, &in, []string{"expected_revision", "expected_serial"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			zone, err := s.unsignDNS(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			encodeDNS(w, zone)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/dns/disable"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/dns/disable")
			var in struct {
				Input DisableDNSInput `json:"input"`
				Actor string          `json:"actor"`
			}
			if !idPattern.MatchString(id) || decodeBody(w, r, &in, []string{"expected_revision", "expected_serial"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			zone, err := s.disableDNS(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			encodeDNS(w, zone)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/wordpress-updates"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/wordpress-updates")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input WordPressUpdatesInput `json:"input"`
				Actor string                `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// The check asks wordpress.org three times, longer than the
			// server's default write deadline allows.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(wordpressUpdatesTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.wordPressUpdates(ctx, id, in.Input, in.Actor)
			var failed *WordPressCheckError
			if errors.As(err, &failed) {
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(struct {
					Error  string `json:"error"`
					Detail string `json:"detail"`
				}{"wordpress_check_failed", failed.Detail})
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/wordpress-update"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/wordpress-update")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input UpdateWordPressInput `json:"input"`
				Actor string               `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision", "core", "plugins", "themes"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// Downloads from wordpress.org take minutes, as the install's do.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(wordpressUpdateTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.updateWordPress(ctx, id, in.Input, in.Actor)
			var failed *WordPressUpdateError
			if errors.As(err, &failed) {
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(struct {
					Error  string `json:"error"`
					Step   string `json:"step"`
					Detail string `json:"detail"`
				}{"wordpress_update_failed", failed.Step, failed.Detail})
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/wordpress-login"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/wordpress-login")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input WordPressLoginInput `json:"input"`
				Actor string              `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision", "secret_sha256", "user_id"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// One WP-CLI run, then one small file.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(wordPressLoginTimeout + fileTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			result, err := s.wordPressLogin(ctx, id, in.Input, in.Actor)
			var failed *WordPressLoginError
			if errors.As(err, &failed) {
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(struct {
					Error  string `json:"error"`
					Reason string `json:"reason"`
					Detail string `json:"detail"`
				}{"wordpress_login_failed", failed.Reason, failed.Detail})
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/placeholder"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/placeholder")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input PlaceholderInput `json:"input"`
				Actor string           `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			result, err := s.installPlaceholder(ctx, id, in.Input, in.Actor)
			var failed *InstallError
			if errors.As(err, &failed) {
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(struct {
					Error  string `json:"error"`
					Step   string `json:"step"`
					Detail string `json:"detail"`
				}{"install_failed", failed.Step, failed.Detail})
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/public-html"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/public-html")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input AdoptInput `json:"input"`
				Actor string     `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			item, err := s.adoptPublicHTML(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(item)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/delete"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/delete")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input DeleteInput `json:"input"`
				Actor string      `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			item, err := s.delete(ctx, id, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(item)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/abandon-create"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/abandon-create")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input AbandonCreateInput `json:"input"`
				Actor string             `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// userdel and the rest run on the operation's own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			item, err := s.abandonCreate(ctx, id, in.Input, in.Actor)
			var refused *AbandonRefusedError
			if errors.As(err, &refused) {
				w.WriteHeader(409)
				json.NewEncoder(w).Encode(struct {
					Error  string `json:"error"`
					Reason string `json:"reason"`
				}{"abandon_refused", refused.Reason})
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(item)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/finish-delete"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/finish-delete")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input FinishDeleteInput `json:"input"`
				Actor string            `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			// userdel and the rest run on the operation's own limit.
			if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
				writeError(w, ErrUnavailable)
				return
			}
			item, err := s.finishDelete(ctx, id, in.Input, in.Actor)
			var refused *DeleteRefusedError
			if errors.As(err, &refused) {
				w.WriteHeader(409)
				json.NewEncoder(w).Encode(struct {
					Error  string `json:"error"`
					Reason string `json:"reason"`
				}{"delete_refused", refused.Reason})
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(item)
		case r.Method == "GET" && r.URL.Path == "/v1/php":
			if r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			status, err := s.phpStatus(ctx)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(status)
		case r.Method == "POST" && r.URL.Path == "/v1/php/install":
			// One PHP version from the fixed list (php.go), journaled.
			var in struct {
				Input PHPInstallInput `json:"input"`
				Actor string          `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"version", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, phpInstallTimeout) {
				return
			}
			result, err := s.installPHP(ctx, in.Input, in.Actor)
			var failed *PHPInstallError
			if errors.As(err, &failed) {
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(struct {
					Error  string `json:"error"`
					Detail string `json:"detail"`
				}{"php_install_failed", failed.Detail})
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "GET" && r.URL.Path == "/v1/mail/certificate":
			// The mail host's certificate (mail_certificate.go), without its key.
			if r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			certificate, err := s.mailCertificate(ctx)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(certificate)
		case r.Method == "POST" && r.URL.Path == "/v1/mail/certificate":
			var in struct {
				Input MailCertificateInput `json:"input"`
				Actor string               `json:"actor"`
			}
			if decodeBodyWithin(w, r, &in, []string{"cert_pem", "key_pem"}, maxCertificateRequestBytes) != nil {
				writeError(w, ErrInvalid)
				return
			}
			result, err := s.setMailCertificate(ctx, in.Input, in.Actor)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(result)
		case r.Method == "GET" && r.URL.Path == "/v1/update":
			if r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			status, err := s.updateStatus(ctx)
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(status)
		case r.Method == "POST" && r.URL.Path == "/v1/update":
			// One release by its tag (update.go), journaled; the updater
			// runs on in its own unit after this answers.
			var in struct {
				Input UpdateInput `json:"input"`
				Actor string      `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"tag", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			status, err := s.startUpdate(ctx, in.Input, in.Actor)
			var failed *UpdateStartError
			if errors.As(err, &failed) {
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(struct {
					Error  string `json:"error"`
					Detail string `json:"detail"`
				}{"update_not_started", failed.Detail})
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			json.NewEncoder(w).Encode(status)
		case r.Method == "GET" && r.URL.Path == "/v1/backup":
			if r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			result, err := s.backupStatus(ctx)
			answerBackup(w, result, err)
		case r.Method == "POST" && r.URL.Path == "/v1/backup/target":
			var in struct {
				Input BackupTargetInput `json:"input"`
				Actor string            `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"host", "port", "user", "path", "append_only", "known_hosts", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupTargetTimeout) {
				return
			}
			result, err := s.setBackupTarget(ctx, in.Input, in.Actor)
			answerBackup(w, result, err)
		case r.Method == "POST" && r.URL.Path == "/v1/backup/open":
			var in struct {
				Input BackupOpenInput `json:"input"`
				Actor string          `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"host", "port", "user", "path", "append_only", "known_hosts", "password", "replace", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupTargetTimeout) {
				return
			}
			result, err := s.openBackupTarget(ctx, in.Input, in.Actor)
			answerBackup(w, result, err)
		case r.Method == "POST" && r.URL.Path == "/v1/backup/lock-check":
			var in struct {
				Input BackupLockInput `json:"input"`
				Actor string          `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupTargetTimeout) {
				return
			}
			result, err := s.checkBackupLock(ctx, in.Input, in.Actor)
			answerBackup(w, result, err)
		case r.Method == "POST" && (r.URL.Path == "/v1/backup/password" || r.URL.Path == "/v1/backup/password-saved"):
			var in struct {
				Input BackupPasswordInput `json:"input"`
				Actor string              `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if r.URL.Path == "/v1/backup/password" {
				result, err := s.showBackupPassword(ctx, in.Input, in.Actor)
				answerBackup(w, result, err)
				return
			}
			result, err := s.confirmBackupPassword(ctx, in.Input, in.Actor)
			answerBackup(w, result, err)
		case r.Method == "POST" && r.URL.Path == "/v1/backup/prune":
			var in struct {
				Input PruneInput `json:"input"`
				Actor string     `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupTimeout) {
				return
			}
			result, err := s.pruneBackups(ctx, in.Input, in.Actor)
			answerBackup(w, result, err)
		case r.Method == "POST" && r.URL.Path == "/v1/backup/server":
			var in struct {
				Input ServerCopyInput `json:"input"`
				Actor string          `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupTimeout) {
				return
			}
			result, err := s.backupServer(ctx, in.Input, in.Actor)
			answerBackup(w, result, err)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/backup"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/backup")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input BackupInput `json:"input"`
				Actor string      `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"databases", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupTimeout) {
				return
			}
			result, err := s.backupAccount(ctx, id, in.Input, in.Actor)
			answerBackup(w, result, err)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/backups"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/backups")
			if !idPattern.MatchString(id) || r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupListTimeout) {
				return
			}
			items, err := s.listBackups(ctx, id)
			answerBackup(w, struct {
				Items []Snapshot `json:"items"`
			}{items}, err)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/restore"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/restore")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input RestoreInput `json:"input"`
				Actor string       `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision", "snapshot", "files", "databases", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupTimeout) {
				return
			}
			result, err := s.restoreAccount(ctx, id, in.Input, in.Actor)
			answerBackup(w, result, err)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/backup-files"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/backup-files")
			var in struct {
				Input BackupFilesInput `json:"input"`
				Actor string           `json:"actor"`
			}
			if !idPattern.MatchString(id) || decodeBody(w, r, &in, []string{"snapshot", "path"}) != nil || !validText(in.Actor, 120) {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupListTimeout) {
				return
			}
			// On the request's own time, not ctx's (requestTime): a large
			// backup takes longer, and a reader who leaves ends it.
			list, err := s.listBackupFiles(r.Context(), id, in.Input)
			answerBackup(w, list, err)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/restore-file"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/restore-file")
			var in struct {
				Input RestoreFileInput `json:"input"`
				Actor string           `json:"actor"`
			}
			if !idPattern.MatchString(id) || decodeBody(w, r, &in, []string{"expected_revision", "snapshot", "path", "copy_as", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupTimeout) {
				return
			}
			result, err := s.restoreBackupFile(ctx, id, in.Input, in.Actor)
			answerBackup(w, result, err)
		case r.Method == "GET" && r.URL.Path == "/v1/backup/old-websites":
			if r.ContentLength != 0 {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupListTimeout) {
				return
			}
			items, err := s.oldWebsites(ctx)
			answerBackup(w, struct {
				Items []OldWebsite `json:"items"`
			}{items}, err)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/restore-old"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/restore-old")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input OldRestoreInput `json:"input"`
				Actor string          `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"expected_revision", "account_id", "snapshot", "databases", "reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupTimeout) {
				return
			}
			result, err := s.restoreOldWebsite(ctx, id, in.Input, in.Actor)
			answerBackup(w, result, err)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/accounts/") && strings.HasSuffix(r.URL.Path, "/drill"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/accounts/"), "/drill")
			if !idPattern.MatchString(id) {
				writeError(w, ErrInvalid)
				return
			}
			var in struct {
				Input DrillInput `json:"input"`
				Actor string     `json:"actor"`
			}
			if decodeBody(w, r, &in, []string{"reason"}) != nil {
				writeError(w, ErrInvalid)
				return
			}
			if !backupDeadline(w, backupTimeout) {
				return
			}
			result, err := s.drillAccount(ctx, id, in.Input, in.Actor)
			answerBackup(w, result, err)
		case siteToolsRoute(r.URL.Path):
			serveSiteTools(ctx, w, r, s)
		default:
			writeError(w, ErrNotFound)
		}
	})
}

// backupDeadline lets a backup operation's answer wait for its own limit,
// which is longer than the server's default write deadline.
func backupDeadline(w http.ResponseWriter, limit time.Duration) bool {
	if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(limit + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
		writeError(w, ErrUnavailable)
		return false
	}
	return true
}

// answerBackup writes a backup operation's result, or 422 backup_failed
// with the failed step and the end of its output, or the usual error.
func answerBackup(w http.ResponseWriter, result any, err error) {
	var failed *BackupError
	if errors.As(err, &failed) {
		w.WriteHeader(422)
		json.NewEncoder(w).Encode(struct {
			Error  string `json:"error"`
			Step   string `json:"step"`
			Detail string `json:"detail"`
		}{"backup_failed", failed.Step, failed.Detail})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	json.NewEncoder(w).Encode(result)
}

// emailRoutePattern matches the account's email routes (email.go).
var emailRoutePattern = regexp.MustCompile(`^/v1/accounts/([^/]+)/email(|/enable|/allowance|/disable|/mailbox-create|/mailbox-password|/mailbox-quota|/mailbox-delete|/forwarder-set|/forwarder-delete|/catch-all)$`)

func serveEmail(ctx context.Context, w http.ResponseWriter, r *http.Request, s *store) {
	match := emailRoutePattern.FindStringSubmatch(r.URL.Path)
	id, op := match[1], match[2]
	var out EmailDomain
	err := ErrInvalid
	switch {
	case !idPattern.MatchString(id):
	case r.Method == "GET" && op == "" && r.ContentLength == 0:
		out, err = s.email(ctx, id)
	case r.Method != "POST":
	case op == "/enable":
		out, err = emailRequest(ctx, w, r, id, s.enableEmail, "expected_revision", "allowance_mb")
	case op == "/allowance":
		out, err = emailRequest(ctx, w, r, id, s.setEmailAllowance, "expected_revision", "allowance_mb")
	case op == "/disable":
		out, err = emailRequest(ctx, w, r, id, s.disableEmail, "expected_revision", "domain")
	case op == "/mailbox-create":
		out, err = emailRequest(ctx, w, r, id, s.createMailbox, "expected_revision", "name", "password", "quota_mb")
	case op == "/mailbox-password":
		out, err = emailRequest(ctx, w, r, id, s.setMailboxPassword, "expected_revision", "name", "password")
	case op == "/mailbox-quota":
		out, err = emailRequest(ctx, w, r, id, s.setMailboxQuota, "expected_revision", "name", "quota_mb")
	case op == "/mailbox-delete":
		out, err = emailRequest(ctx, w, r, id, s.deleteMailbox, "expected_revision", "expected_version", "name")
	case op == "/forwarder-set":
		out, err = emailRequest(ctx, w, r, id, s.setForwarder, "expected_revision", "expected_version", "name", "new", "to")
	case op == "/forwarder-delete":
		out, err = emailRequest(ctx, w, r, id, s.deleteForwarder, "expected_revision", "expected_version", "name")
	case op == "/catch-all":
		out, err = emailRequest(ctx, w, r, id, s.setCatchAll, "expected_revision", "expected_version", "name")
	}
	if err != nil {
		writeError(w, err)
		return
	}
	json.NewEncoder(w).Encode(out)
}

// emailRequest reads one email change's input, with only its keys, and
// makes the change.
func emailRequest[T any](ctx context.Context, w http.ResponseWriter, r *http.Request, id string, change func(context.Context, string, T, string) (EmailDomain, error), keys ...string) (EmailDomain, error) {
	var in struct {
		Input T      `json:"input"`
		Actor string `json:"actor"`
	}
	if decodeBody(w, r, &in, keys) != nil {
		return EmailDomain{}, ErrInvalid
	}
	return change(ctx, id, in.Input, in.Actor)
}

func writeError(w http.ResponseWriter, err error) {
	code, status := "unavailable", 503
	switch {
	case errors.Is(err, ErrContainersOff):
		code, status = "containers_off", 409
	case errors.Is(err, ErrFirewallOff):
		code, status = "firewall_off", 409
	case errors.Is(err, ErrFirewallMissing):
		code, status = "firewall_missing", 409
	case errors.Is(err, ErrMailMoveEnded):
		code, status = "mail_move_ended", 409
	case errors.Is(err, ErrMailMoveChanged):
		code, status = "mail_move_changed", 409
	case errors.Is(err, ErrMailCopyBusy):
		code, status = "mail_copy_busy", 409
	case errors.Is(err, ErrMailCopyNotReady):
		code, status = "mail_copy_not_ready", 409
	case errors.Is(err, ErrMailFinishKey):
		code, status = "mail_finish_key", 503
	case errors.Is(err, ErrMailFinishState):
		code, status = "mail_finish_state", 503
	case errors.Is(err, ErrMailMoveNotStarted):
		code, status = "mail_move_not_started", 503
	case errors.Is(err, ErrMailMoveUnsaved):
		code, status = "mail_move_unsaved", 503
	case errors.Is(err, ErrMailMoveStopped):
		code, status = "mail_move_stopped", 503
	case errors.Is(err, ErrEmailOff):
		code, status = "email_off", 409
	case errors.Is(err, ErrEmailNotHosted):
		code, status = "email_not_hosted", 409
	case errors.Is(err, ErrEmailDomainTaken):
		code, status = "email_domain_taken", 409
	case errors.Is(err, ErrMailboxTaken):
		code, status = "mailbox_taken", 409
	case errors.Is(err, ErrMailboxNotFound):
		code, status = "mailbox_not_found", 404
	case errors.Is(err, ErrWebmailData):
		code, status = "webmail_data", 503
	case errors.Is(err, ErrForwarderTaken):
		code, status = "forwarder_taken", 409
	case errors.Is(err, ErrForwarderNotFound):
		code, status = "forwarder_not_found", 404
	case errors.Is(err, ErrForwarderLimit):
		code, status = "forwarder_limit", 409
	case errors.Is(err, ErrForwarderNamed):
		code, status = "forwarder_named", 409
	case errors.Is(err, ErrForwardTo):
		code, status = "forward_to", 422
	case errors.Is(err, ErrForwardToForwarder):
		code, status = "forward_to_forwarder", 422
	case errors.Is(err, ErrForwardRefused):
		code, status = "forward_refused", 422
	case errors.Is(err, ErrEmailStale):
		code, status = "email_stale", 409
	case errors.Is(err, ErrForwardersOff):
		code, status = "forwarders_off", 409
	case errors.Is(err, ErrMailQueueOld):
		code, status = "mail_queue_old", 409
	case errors.Is(err, ErrMailSettingsOff):
		code, status = "mail_settings_off", 409
	case errors.Is(err, ErrExchangeOn):
		code, status = "mail_exchange_on", 409
	case errors.Is(err, ErrReplyDays):
		code, status = "reply_days", 422
	case errors.Is(err, ErrMailboxLimit):
		code, status = "mailbox_limit", 409
	case errors.Is(err, ErrEmailAllowance):
		code, status = "email_allowance", 409
	case errors.Is(err, ErrMailboxPasswordWeak):
		code, status = "mailbox_password_weak", 422
	case errors.Is(err, ErrEmailHosted):
		code, status = "email_hosted", 409
	case errors.Is(err, ErrEmailUnchecked):
		code, status = "email_unchecked", 503
	case errors.Is(err, ErrDNSSetTooLarge):
		code, status = "dns_set_too_large", 422
	case errors.Is(err, ErrInvalid):
		code, status = "invalid", 400
	case errors.Is(err, ErrBackupListBusy):
		code, status = "backup_list_busy", 429
	case errors.Is(err, ErrTerminalLimit):
		code, status = "terminal_limit", 409
	case errors.Is(err, ErrDeleteBusy):
		code, status = "delete_busy", 409
	case errors.Is(err, ErrDomainTaken):
		code, status = "domain_taken", 409
	case errors.Is(err, ErrMailHostName):
		code, status = "mail_host_name", 409
	case errors.Is(err, ErrDNSZoneHosted):
		code, status = "dns_zone_hosted", 409
	case errors.Is(err, ErrDNSUnchecked):
		code, status = "dns_unchecked", 503
	case errors.Is(err, ErrDNSZoneTaken):
		code, status = "dns_zone_taken", 409
	case errors.Is(err, ErrDNSNameTaken):
		code, status = "dns_name_taken", 409
	case errors.Is(err, ErrDNSNameKept):
		code, status = "dns_name_kept", 409
	case errors.Is(err, ErrCronRunning):
		code, status = "cron_running", 409
	case errors.Is(err, ErrDNSOff):
		code, status = "dns_off", 409
	case errors.Is(err, ErrConflict):
		code, status = "conflict", 409
	case errors.Is(err, ErrNotFound):
		code, status = "not_found", 404
	case errors.Is(err, ErrProtectionRefused):
		code, status = "protection_refused", 409
	case errors.Is(err, ErrMalwareRefused):
		code, status = "malware_refused", 409
	case errors.Is(err, ErrWebRejected):
		code, status = "web_rejected", 422
	case errors.Is(err, ErrPHPMissing):
		code, status = "php_missing", 409
	case errors.Is(err, ErrNotWordPress):
		code, status = "not_wordpress", 409
	case errors.Is(err, ErrUpdateNotNewer):
		code, status = "update_not_newer", 409
	case errors.Is(err, ErrCertificateRejected):
		code, status = "certificate_rejected", 422
	case errors.Is(err, ErrRecovery):
		code, status = "recovery", 503
	case errors.Is(err, ErrDeleteStopped):
		code, status = "delete_stopped", 503
	case errors.Is(err, ErrBusy):
		code, status = "busy", 503
	}
	var address string
	if at := (*ForwardAddressError)(nil); errors.As(err, &at) {
		address = at.Address
	}
	var named *NamedBy
	if in := (*ForwarderNamedError)(nil); errors.As(err, &in) {
		named = in.By
	}
	var mailbox string
	if one := (*MailboxError)(nil); errors.As(err, &one) {
		mailbox = one.Name
	}
	var home string
	if in := (*HomesError)(nil); errors.As(err, &in) {
		home = in.Path
	}
	var reason, detail string
	if why := (*ProtectionError)(nil); errors.As(err, &why) {
		reason, detail = why.Code, why.At
	}
	if why := (*MalwareError)(nil); errors.As(err, &why) {
		reason, detail = why.Code, why.Detail
	}
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(struct {
		Error   string   `json:"error"`
		Reason  string   `json:"reason,omitempty"`
		Detail  string   `json:"detail,omitempty"`
		Address string   `json:"address,omitempty"`
		NamedBy *NamedBy `json:"named_by,omitempty"`
		Mailbox string   `json:"mailbox,omitempty"`
		Home    string   `json:"home,omitempty"`
	}{code, reason, detail, address, named, mailbox, home})
}
func decodeBody(w http.ResponseWriter, r *http.Request, out any, inputKeys []string) error {
	return decodeBodyWithin(w, r, out, inputKeys, MaxRequestBytes)
}

// decodeBodyWithin is decodeBody with its own size bound, for the one
// request whose input is larger than MaxRequestBytes.
func decodeBodyWithin(w http.ResponseWriter, r *http.Request, out any, inputKeys []string, limit int64) error {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || params["charset"] != "" && strings.ToLower(params["charset"]) != "utf-8" {
		return ErrInvalid
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || !utf8.Valid(b) {
		return ErrInvalid
	}
	keys := map[string]bool{}
	for _, key := range inputKeys {
		keys[key] = true
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if strictObject(d, map[string]bool{"input": true, "actor": true}, true, keys, false) != nil {
		return ErrInvalid
	}
	if _, err = d.Token(); err != io.EOF {
		return ErrInvalid
	}
	d = json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return ErrInvalid
	}
	return nil
}
func strictObject(d *json.Decoder, allowed map[string]bool, requireAll bool, nested map[string]bool, nestedRequireAll bool) error {
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for d.More() {
		token, err = d.Token()
		key, ok := token.(string)
		if err != nil || !ok || !allowed[key] || seen[key] {
			return ErrInvalid
		}
		seen[key] = true
		if key == "input" && nested != nil {
			if strictObject(d, nested, nestedRequireAll, nil, false) != nil {
				return ErrInvalid
			}
		} else if key == "limits" && nested == nil {
			// A plan's limits inside the input, in bounds. All zeros would
			// decode as limits left out.
			var raw json.RawMessage
			if d.Decode(&raw) != nil {
				return ErrInvalid
			}
			if _, err := decodeLimits(raw); err != nil {
				return ErrInvalid
			}
		} else if key == "redirects" && nested == nil {
			// A site's redirects inside the input: an array of objects, each
			// with only its own keys, each once, in this case.
			var raw []json.RawMessage
			if d.Decode(&raw) != nil || raw == nil {
				return ErrInvalid
			}
			for _, item := range raw {
				if strictObject(json.NewDecoder(bytes.NewReader(item)), map[string]bool{"domain": true, "path": true, "target": true, "status": true}, false, nil, false) != nil {
					return ErrInvalid
				}
			}
		} else if key == "settings" && nested == nil {
			// A site's PHP settings inside the input: an array of objects,
			// each with exactly a name and a value, each once, in this case.
			var raw []json.RawMessage
			if d.Decode(&raw) != nil || raw == nil {
				return ErrInvalid
			}
			for _, item := range raw {
				if strictObject(json.NewDecoder(bytes.NewReader(item)), map[string]bool{"name": true, "value": true}, true, nil, false) != nil {
					return ErrInvalid
				}
			}
		} else if key == "mailboxes" && nested == nil {
			// The mailboxes a move brings, inside the input: an array of
			// objects, each with only its own keys, each once, in this case.
			var raw []json.RawMessage
			if d.Decode(&raw) != nil || raw == nil {
				return ErrInvalid
			}
			for _, item := range raw {
				if strictObject(json.NewDecoder(bytes.NewReader(item)), map[string]bool{"name": true, "size_mb": true, "password": true, "new_password": true}, false, nil, false) != nil {
					return ErrInvalid
				}
			}
		} else {
			var raw json.RawMessage
			if d.Decode(&raw) != nil || bytes.Equal(raw, []byte("null")) {
				return ErrInvalid
			}
		}
	}
	token, err = d.Token()
	if err != nil || token != json.Delim('}') {
		return ErrInvalid
	}
	if requireAll && len(seen) != len(allowed) {
		return ErrInvalid
	}
	return nil
}
