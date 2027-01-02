package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/operator"
	"sifruno/internal/servers"
	"sifruno/internal/sitebackups"
)

func createScopedToken(t *testing.T, f siteFixture, cookie *http.Cookie, csrf, scope string) string {
	t.Helper()
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "Token " + scope, "scope": scope}, cookie, csrf)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.Scope != scope {
		t.Fatalf("create %s token: %d %s", scope, w.Code, w.Body.String())
	}
	return created.Token
}

// Every route of the panel, and every one in its API description, asked with a
// look token on the server and over the network: only the reading opens. A
// route added later that opens fails here.
func TestLookTokenOpensNothingButTheReading(t *testing.T) {
	f := websiteFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	token := createScopedToken(t, f, cookie, csrf, "look")

	_, mux := build(Options{Operator: f.manager})
	patterns := map[string]bool{}
	for _, pattern := range mux.patterns {
		patterns[pattern] = true
	}
	spec := adminSpec(t, f)
	var described struct {
		Paths map[string]map[string]json.RawMessage
	}
	if spec.Code != 200 || json.Unmarshal(spec.Body.Bytes(), &described) != nil || len(described.Paths) < 100 {
		t.Fatalf("OpenAPI: %d", spec.Code)
	}
	for path, methods := range described.Paths {
		for method := range methods {
			patterns[strings.ToUpper(method)+" "+path] = true
		}
	}
	if len(patterns) < 200 {
		t.Fatalf("only %d routes to try", len(patterns))
	}
	fill := strings.NewReplacer("{account_id}", strings.Repeat("a", 32), "{id}", strings.Repeat("b", 32), "{username}", "shop", "{kind}", "error",
		"{name}", "x", "{backupID}", "backup-1", "{path...}", "x")
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	opened := []string{}
	for pattern := range patterns {
		method, path, found := strings.Cut(pattern, " ")
		if !found {
			method, path = "", pattern
		}
		if !strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/openapi") {
			continue // the panel's page and the refused compatibility paths
		}
		path = fill.Replace(path)
		methods := []string{method}
		if method == "" {
			methods = []string{"GET", "POST"}
		}
		if method == "GET" {
			methods = append(methods, "HEAD")
		}
		for _, method := range append(methods, "PUT", "DELETE", "PATCH", "POST") {
			for _, network := range []bool{false, true} {
				h := f.handler
				if network {
					h = remote
				}
				w := clientRequest(h, network, method, path, token, map[string]string{})
				switch {
				case w.Code == 403 || w.Code == 405 || w.Code == 404:
				case method == "GET" && path == lookPath && w.Code == 200:
					opened = append(opened, pattern)
				default:
					t.Errorf("network=%v %s %s with a look token: %d %.200s", network, method, path, w.Code, w.Body.String())
				}
			}
		}
	}
	if !slices.Contains(opened, "GET "+lookPath) {
		t.Fatalf("the reading itself did not open: %v", opened)
	}
}

func TestLookReading(t *testing.T) {
	f, _, _, _, _ := actionsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	look := createScopedToken(t, f, cookie, csrf, "look")
	admin := createScopedToken(t, f, cookie, csrf, "admin")
	if w := clientRequest(f.handler, false, "GET", lookPath, admin, nil); w.Code != 403 || problemError(t, w) != "token_not_look" {
		t.Fatalf("an admin token reads it: %d %s", w.Code, w.Body.String())
	}
	if w := clientRequest(f.handler, false, "GET", lookPath, "", nil); w.Code != 401 {
		t.Fatalf("nobody reads it: %d %s", w.Code, w.Body.String())
	}
	for name, w := range map[string]string{"token": clientRequest(f.handler, false, "GET", lookPath, look, nil).Body.String(), "session": websiteRequest(f.handler, "GET", lookPath, nil, cookie, "").Body.String()} {
		var out map[string]any
		if json.Unmarshal([]byte(w), &out) != nil || out["websites_known"] != true || out["website_count"] != 1.0 || !strings.Contains(w, `"domain":"example.com"`) {
			t.Fatalf("%s: %s", name, w)
		}
		// What leaves the server, key by key.
		keys := []string{}
		for key := range out {
			keys = append(keys, key)
		}
		for _, site := range out["websites"].([]any) {
			for key := range site.(map[string]any) {
				keys = append(keys, "website."+key)
			}
		}
		slices.Sort(keys)
		// $schema is added to every answer and names the address asked.
		allowed := []string{"$schema", "disk", "memory", "name", "offers", "update", "version", "website.attention", "website.domain", "website.id", "website.state", "website_count", "websites", "websites_known"}
		for _, key := range slices.Compact(keys) {
			if !slices.Contains(allowed, key) {
				t.Errorf("%s: the reading holds %q: say in internal/servers why it may leave the server", name, key)
			}
		}
		for _, secret := range []string{"username", "/home/", "admin_url", "sfr_"} {
			if strings.Contains(w, secret) {
				t.Errorf("%s: the reading holds %q: %s", name, secret, w)
			}
		}
	}
}

func TestLookAttention(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	fine := Website{State: "active", HTTPS: WebsiteHTTPS{On: true, NotAfter: at(60 * 24 * time.Hour)}, LastBackup: &sitebackups.BackupResult{Status: "succeeded", FinishedAt: now.Add(-time.Hour)}}
	for name, c := range map[string]struct {
		change  func(*Website)
		backups bool
		want    []string
	}{
		"nothing":            {func(*Website) {}, true, []string{}},
		"repair":             {func(s *Website) { s.State = "recovery_required" }, true, []string{servers.Repair}},
		"partly deleted":     {func(s *Website) { s.State, s.HTTPS = partlyDeleted, WebsiteHTTPS{} }, true, []string{servers.Repair}},
		"folder":             {func(s *Website) { s.SiteFolderChanged = true }, true, []string{servers.FolderChanged}},
		"no certificate":     {func(s *Website) { s.HTTPS = WebsiteHTTPS{} }, true, []string{servers.NoCertificate}},
		"expired":            {func(s *Website) { s.HTTPS.NotAfter = at(-time.Hour) }, true, []string{servers.CertificateExpired}},
		"not renewed":        {func(s *Website) { s.HTTPS.NotAfter = at(13 * 24 * time.Hour) }, true, []string{servers.CertificateNotRenewed}},
		"suspended":          {func(s *Website) { s.State, s.HTTPS = "suspended", WebsiteHTTPS{} }, true, []string{}},
		"disk":               {func(s *Website) { s.Usage = &WebsiteUsage{DiskUsedBytes: 80, DiskLimitBytes: 100} }, true, []string{servers.Disk}},
		"disk with no limit": {func(s *Website) { s.Usage = &WebsiteUsage{DiskUsedBytes: 80} }, true, []string{}},
		"old backup":         {func(s *Website) { s.LastBackup.FinishedAt = now.Add(-49 * time.Hour) }, true, []string{servers.Backup}},
		"failed backup":      {func(s *Website) { s.LastBackup.Status = "failed" }, true, []string{servers.Backup}},
		"never backed up":    {func(s *Website) { s.LastBackup, s.WaitsFirstNightly = nil, new(false) }, true, []string{servers.Backup}},
		"waits its first":    {func(s *Website) { s.LastBackup, s.WaitsFirstNightly = nil, new(true) }, true, []string{}},
		"no backup storage":  {func(s *Website) { s.LastBackup.Status = "failed" }, false, []string{}},
	} {
		site := fine
		backup := *fine.LastBackup
		site.LastBackup = &backup
		c.change(&site)
		if got := lookAttention(site, c.backups, now); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
