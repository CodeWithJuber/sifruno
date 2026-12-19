package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"sifruno/internal/operator"
)

// loopbackReads are the readings and the API description that loopback
// once served without a session.
var loopbackReads = []string{"/api/v1/server", "/api/v1/services", "/api/v1/status", "/api/v1/platform", "/api/v1/trail", "/api/v1/budget", "/openapi.json", "/openapi.yaml", "/openapi-3.0.json", "/openapi-3.0.yaml"}

// A customer's PHP and cron jobs run on this server and reach 127.0.0.1, so
// on loopback every API and spec route needs what it needs over HTTPS: an
// admin's session, an API token, or a customer session the table admits.
func TestLoopbackReadsNeedSignIn(t *testing.T) {
	f, _, _, site, _ := domainsFixture(t)
	for _, path := range append(loopbackReads, "/api/v1/not-yet-written") {
		for _, method := range []string{"GET", "HEAD"} {
			if w := websiteRequest(f.handler, method, path, nil, nil, ""); w.Code != 401 {
				t.Fatalf("%s %s without a session: %d %s", method, path, w.Code, w.Body.String())
			}
		}
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/server", nil, nil, ""); problem(w) != "unauthorized" {
		t.Fatalf("no-session answer: %s", w.Body.String())
	}

	cookie, csrf := websiteSignIn(t, f)
	for _, path := range loopbackReads {
		want := 200
		if path == "/api/v1/budget" || path == "/api/v1/trail" {
			want = 503 // The fixture has no such store: the handler answered.
		}
		if w := websiteRequest(f.handler, "GET", path, nil, cookie, ""); w.Code != want {
			t.Fatalf("admin GET %s: %d %s", path, w.Code, w.Body.String())
		}
	}

	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, cookie, csrf)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("create token: %d %s", w.Code, w.Body.String())
	}
	if w := clientRequest(f.handler, false, "GET", "/api/v1/server", created.Token, nil); w.Code != 200 {
		t.Fatalf("token GET /api/v1/server: %d %s", w.Code, w.Body.String())
	}
	if w := clientRequest(f.handler, false, "GET", "/api/v1/trail", created.Token, nil); w.Code != 403 || problem(w) != "token_not_allowed" {
		t.Fatalf("token GET /api/v1/trail: %d %s", w.Code, w.Body.String())
	}
	if w := clientRequest(f.handler, false, "GET", "/api/v1/server", "sfr_"+created.ID, nil); w.Code != 401 {
		t.Fatalf("wrong token GET /api/v1/server: %d %s", w.Code, w.Body.String())
	}

	customer, _ := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	for _, path := range loopbackReads {
		if w := websiteRequest(f.handler, "GET", path, nil, customer, ""); w.Code != 403 || problem(w) != "customer_not_allowed" {
			t.Fatalf("customer GET %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, customer, ""); w.Code != 200 {
		t.Fatalf("customer's own website: %d %s", w.Code, w.Body.String())
	}
}

// The gate reads the raw path and the mux cleans it afterwards, so a path
// that only cleans to a reading must still never hand one out unsigned.
func TestLoopbackReadsPathVariantsNeedSignIn(t *testing.T) {
	f, _, _, _, _ := domainsFixture(t)
	for _, path := range []string{"//api/v1/server", "/api//v1/server", "/api/v1/session/../server", "/api/v1/session/%2e%2e/server", "/api/v1/server/", "/api/v1/sessionX", "/API/v1/server", "/./api/v1/server"} {
		w := websiteRequest(f.handler, "GET", path, nil, nil, "")
		if w.Code == 200 && !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("GET %s without a session served %s: %s", path, w.Header().Get("Content-Type"), w.Body.String())
		}
	}
}

// Without a session the way in still works on loopback: the panel page and
// its assets, the sign-in check, first-run setup status and sign-in itself.
// The WHM paths keep their own answer.
func TestLoopbackWayInNeedsNoSession(t *testing.T) {
	f := websiteFixture(t)
	page := New(Options{Operator: f.manager, AllowedOrigins: []string{"http://127.0.0.1:8080"}, UI: fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html>Sifruno</html>")}, "assets/app.js": &fstest.MapFile{Data: []byte("ok")}}})
	for _, path := range []string{"/", "/websites", "/server", "/assets/app.js"} {
		if w := websiteRequest(page, "GET", path, nil, nil, ""); w.Code != 200 {
			t.Fatalf("GET %s without a session: %d", path, w.Code)
		}
	}
	for _, path := range []string{"/api/v1/session", "/api/v1/session/setup", "/api/v1/session/passkey-login"} {
		if w := websiteRequest(f.handler, "GET", path, nil, nil, ""); w.Code != 200 {
			t.Fatalf("GET %s without a session: %d %s", path, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(f.handler, "GET", "/json-api/version", nil, nil, ""); w.Code != 501 {
		t.Fatalf("WHM path without WHM: %d", w.Code)
	}
	websiteSignIn(t, f)
}

// adminSpec reads the API description with an admin's session, which
// loopback needs as HTTPS does.
func adminSpec(t *testing.T, f siteFixture) *httptest.ResponseRecorder {
	t.Helper()
	cookie, _ := websiteSignIn(t, f)
	return websiteRequest(f.handler, "GET", "/openapi.json", nil, cookie, "")
}

// signedIn is New with an operator added to o, and an admin's session on it.
func signedIn(t *testing.T, o Options) (http.Handler, *http.Cookie) {
	t.Helper()
	m, err := operator.Open(filepath.Join(realTempDir(t), "operator"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(m.AccessKeyPath())
	if err != nil {
		t.Fatal("fixture access key unavailable")
	}
	o.Operator = m
	if len(o.AllowedOrigins) == 0 {
		o.AllowedOrigins = []string{"http://127.0.0.1:8080"}
	}
	h := New(o)
	cookie, _ := websiteSignIn(t, siteFixture{handler: h, key: strings.TrimSpace(string(key))})
	return h, cookie
}
