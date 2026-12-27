package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/aihelp"
)

const aiKey = "test-key-not-real-aihelp-9876"

// aiStandIn is a service that speaks the OpenAI chat format.
type aiStandIn struct {
	*httptest.Server
	paths, bodies, auths []string
	status               int
	answer               string
}

func newAIStandIn(t *testing.T) *aiStandIn {
	s := &aiStandIn{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s.paths, s.bodies, s.auths = append(s.paths, r.URL.Path), append(s.bodies, string(raw)), append(s.auths, r.Header.Get("Authorization"))
		if r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"data":[{"id":"example-model"}]}`)
			return
		}
		if s.status != 0 {
			w.WriteHeader(s.status)
			io.WriteString(w, `{"error":{"message":"refused `+aiKey+`"}}`)
			return
		}
		io.WriteString(w, s.answer)
	}))
	t.Cleanup(s.Close)
	return s
}

func openAIStore(t *testing.T) *aihelp.Store {
	t.Helper()
	store, err := aihelp.Open(filepath.Join(realTempDir(t), "ai-help"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestAIHelpSettings(t *testing.T) {
	f := websiteFixture(t)
	store := openAIStore(t)
	f.handler = New(Options{Operator: f.manager, AIHelp: store, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	standIn := newAIStandIn(t)
	cookie, csrf := websiteSignIn(t, f)
	do := func(method, path string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := websiteRequest(f.handler, method, path, body, cookie, csrf)
		if strings.Contains(w.Body.String(), aiKey) {
			t.Fatalf("the answer holds the key: %d %s", w.Code, w.Body.String())
		}
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	view := func(w *httptest.ResponseRecorder) (v AIHelp) {
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return
	}
	if v := view(do("GET", aiHelpPath, nil, 200)); v.On || v.Kind != "" || v.Service != "" {
		t.Fatalf("%+v", v)
	}
	do("POST", aiHelpModelsPath, map[string]any{"kind": "other", "address": standIn.URL, "key": aiKey}, 200)
	if len(standIn.paths) != 1 || standIn.auths[0] != "Bearer "+aiKey {
		t.Fatalf("%v", standIn.paths)
	}
	if s, _ := store.Read(); s.On() {
		t.Fatal("loading the models saved something")
	}
	save := map[string]any{"kind": "other", "address": standIn.URL, "key": aiKey, "model": "example-model", "expected_revision": 0}
	if v := view(do("POST", aiHelpPath, save, 200)); !v.On || !v.KeySaved || !v.Local || v.Revision != 1 {
		t.Fatalf("%+v", v)
	}
	do("POST", aiHelpPath, save, 409)
	do("POST", aiHelpPath, map[string]any{"kind": "other", "address": "http://ai.example.test", "model": "m", "expected_revision": 1}, 422)
	// The saved key goes nowhere else.
	do("POST", aiHelpModelsPath, map[string]any{"kind": "other", "address": "https://ai.example.test"}, 422)
	do("POST", aiHelpPath, map[string]any{"kind": "claude", "model": "example-model", "expected_revision": 1}, 422)
	do("POST", aiHelpPath, map[string]any{"off": true, "extra": "x", "expected_revision": 1}, 422)
	if w := websiteRequest(f.handler, "POST", aiHelpPath, map[string]any{"off": true, "expected_revision": 1}, cookie, ""); w.Code != 403 {
		t.Fatalf("no CSRF: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "GET", aiHelpPath, nil, nil, ""); w.Code != 401 {
		t.Fatalf("no session: %d", w.Code)
	}
	// Never an API token.
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, cookie, csrf)
	var made struct{ Token string }
	if w.Code/100 != 2 || json.Unmarshal(w.Body.Bytes(), &made) != nil || made.Token == "" {
		t.Fatalf("token %d %s", w.Code, w.Body.String())
	}
	for _, c := range [][2]string{{"GET", aiHelpPath}, {"POST", aiHelpPath}, {"POST", aiHelpModelsPath}} {
		if w := tokenRequest(f.handler, c[0], c[1], made.Token); w.Code != 403 {
			t.Fatalf("token on %v: %d %s", c, w.Code, w.Body.String())
		}
	}
	if v := view(do("POST", aiHelpPath, map[string]any{"off": true, "expected_revision": 1}, 200)); v.On || v.KeySaved {
		t.Fatalf("%+v", v)
	}
	if len(standIn.paths) != 1 {
		t.Fatalf("saving connected: %v", standIn.paths)
	}
}

func tokenRequest(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, strings.NewReader(`{}`))
	r.RemoteAddr = "127.0.0.1:14000"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
