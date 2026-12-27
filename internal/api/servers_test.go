package api

import (
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/operator"
	"sifruno/internal/servers"
)

// Two panels: the other one is a real panel behind a TLS listener, with a
// look token made there; this one saves it and reads it.
func TestServersPageReadsAnotherPanel(t *testing.T) {
	other, _, _, _, _ := actionsFixture(t)
	otherCookie, otherCSRF := websiteSignIn(t, other)
	token := createScopedToken(t, other, otherCookie, otherCSRF, "look")

	var asked atomic.Int32
	remote := operator.Remote(other.handler, []string{"127.0.0.1"})
	listener := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		remote.ServeHTTP(w, r)
	}))
	t.Cleanup(listener.Close)
	roots := x509.NewCertPool()
	roots.AddCert(listener.Certificate())

	f := websiteFixture(t)
	dir := filepath.Join(realTempDir(t), "servers")
	store, err := servers.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	activity, err := activitylog.Open(filepath.Join(realTempDir(t), "activity"))
	if err != nil {
		t.Fatal(err)
	}
	f.handler = New(Options{Operator: f.manager, Servers: store, Activity: activity, ServersClient: &servers.Client{TestRoots: roots, TestLoopback: true}, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)

	said := []string{}
	do := func(method, path string, body any, csrfToken string) *httptest.ResponseRecorder {
		w := websiteRequest(f.handler, method, path, body, cookie, csrfToken)
		said = append(said, w.Body.String())
		return w
	}
	var list ServerList
	w := do("GET", serversPath, nil, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Servers) != 0 || list.Max != 20 {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}
	add := map[string]any{"name": "Office", "address": listener.URL, "token": token, "expected_revision": 0}
	if w := do("POST", serversPath, add, ""); w.Code != 403 {
		t.Fatalf("without CSRF: %d %s", w.Code, w.Body.String())
	}
	if w := do("POST", serversPath, map[string]any{"address": listener.URL, "token": token, "expected_revision": 0, "extra": 1}, csrf); w.Code != 422 && w.Code != 400 {
		t.Fatalf("an unknown key: %d %s", w.Code, w.Body.String())
	}
	w = do("POST", serversPath, add, csrf)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Servers) != 1 || list.Revision != 1 {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	if asked.Load() != 0 {
		t.Fatal("saving or listing asked the other server")
	}
	id := list.Servers[0].ID

	// Read twice: the other server is asked once.
	var readings ServerReadings
	for range 2 {
		w = do("GET", serverReadingsPath, nil, "")
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &readings) != nil {
			t.Fatalf("read: %d %s", w.Code, w.Body.String())
		}
	}
	if asked.Load() != 1 {
		t.Fatalf("asked %d times in a minute", asked.Load())
	}
	if len(readings.Others) != 1 || readings.Others[0].Problem != nil || readings.Others[0].Reading == nil || len(readings.Others[0].Reading.Websites) != 1 || readings.Others[0].Reading.Websites[0].Domain != "example.com" {
		t.Fatalf("reading: %+v", readings.Others)
	}
	if !readings.This.WebsitesKnown && readings.This.Version == "" {
		t.Fatalf("this server: %+v", readings.This)
	}

	// A new name keeps the token; a new address needs it again.
	if w := do("POST", serversPath+"/"+id, map[string]any{"name": "Desk", "address": listener.URL, "expected_revision": 1}, csrf); w.Code != 200 {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	if w := do("POST", serversPath+"/"+id, map[string]any{"address": "https://elsewhere.example.com", "expected_revision": 2}, csrf); w.Code != 422 || !strings.Contains(w.Body.String(), "address changed") {
		t.Fatalf("moved without the token: %d %s", w.Code, w.Body.String())
	}
	// A revoked token says so, at once after it is saved anew.
	if w := do("POST", serversPath+"/"+id, map[string]any{"address": listener.URL, "token": "sfr_" + strings.Repeat("z", 43), "expected_revision": 2}, csrf); w.Code != 200 {
		t.Fatalf("new token: %d %s", w.Code, w.Body.String())
	}
	w = do("GET", serverReadingsPath, nil, "")
	readings = ServerReadings{}
	if json.Unmarshal(w.Body.Bytes(), &readings) != nil || len(readings.Others) != 1 || readings.Others[0].Problem == nil || readings.Others[0].Problem.Kind != "token" {
		t.Fatalf("refused token: %s", w.Body.String())
	}

	// No token of this panel reaches these routes, whatever its access.
	for _, scope := range []string{"admin", "websites", "websites_sign_in", "look"} {
		own := createScopedToken(t, f, cookie, csrf, scope)
		for _, route := range []struct{ method, path string }{{"GET", serversPath}, {"GET", serverReadingsPath}, {"POST", serversPath}, {"POST", serversPath + "/" + id}, {"POST", serversPath + "/" + id + "/remove"}} {
			if w := clientRequest(f.handler, false, route.method, route.path, own, map[string]any{"expected_revision": 3}); w.Code != 403 {
				t.Errorf("%s token on %s %s: %d %s", scope, route.method, route.path, w.Code, w.Body.String())
			}
		}
	}

	if w := do("POST", serversPath+"/"+id+"/remove", map[string]any{"expected_revision": 3}, csrf); w.Code != 200 {
		t.Fatalf("remove: %d %s", w.Code, w.Body.String())
	}
	if raw, _ := os.ReadFile(store.Path()); strings.Contains(string(raw), "sfr_") {
		t.Fatal("the removed server's token is still saved")
	}
	activity.Sync() // entries are written behind the requests
	record := websiteRequest(f.handler, "GET", activityPath, nil, cookie, "").Body.String()
	for _, operation := range []string{"add-server", "change-server", "remove-server"} {
		if !strings.Contains(record, operation) {
			t.Errorf("Activity has no %s: %s", operation, record)
		}
	}
	said = append(said, record)
	for _, body := range said {
		if strings.Contains(body, token) || strings.Contains(body, "sfr_zz") {
			t.Fatalf("a token is in an answer: %s", body)
		}
	}
	if err := os.WriteFile(store.Path(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{serversPath, serverReadingsPath} {
		if w := do("GET", path, nil, ""); w.Code != 503 {
			t.Errorf("damaged list at %s: %d %s", path, w.Code, w.Body.String())
		}
	}
}

// Servers with a kept answer beside servers that fail at once: under the race
// detector, or often enough, a write outside the lock stops the program.
func TestServerCacheKeepsAndAsksTogether(t *testing.T) {
	c := &serverCache{}
	list := []servers.Server{}
	for i := range servers.MaxServers {
		list = append(list, servers.Server{ID: strconv.Itoa(i), Address: "https://127.0.0.1:1", Token: "x"})
	}
	for round := range 200 {
		for i := range len(list) / 2 {
			list[i].Token = strconv.Itoa(round)
		}
		for i, got := range c.read(t.Context(), &servers.Client{}, list, time.Now) {
			if got.ID != list[i].ID || got.Problem == nil {
				t.Fatalf("round %d: %+v", round, got)
			}
		}
	}
}
