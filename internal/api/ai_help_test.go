package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/aihelp"
	"sifruno/internal/hostaccounts"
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

func TestAIHelpExplain(t *testing.T) {
	f, runner, broker := toolsFixture(t)
	store := openAIStore(t)
	activity, err := activitylog.Open(filepath.Join(realTempDir(t), "activity"))
	if err != nil {
		t.Fatal(err)
	}
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, AIHelp: store, Activity: activity, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	site := makeSite(t, runner, "example.com", "8.3")
	other := makeSite(t, runner, "other.example", "8.3")
	id := site.Result.AccountID
	preview, send := "/api/v1/ai-help/websites/"+id+"/preview", "/api/v1/ai-help/websites/"+id+"/send"
	standIn := newAIStandIn(t)
	standIn.answer = `{"choices":[{"message":{"content":"The database <b>password</b> is wrong."},"finish_reason":"stop"}]}`
	cookie, csrf := websiteSignIn(t, f)
	do := func(method, path string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := websiteRequest(f.handler, method, path, body, cookie, csrf)
		if w.Code != want || strings.Contains(w.Body.String(), aiKey) {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	shown := func() (p AIHelpPreview) {
		t.Helper()
		if err := json.Unmarshal(do("POST", preview, map[string]any{}, 200).Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return
	}
	// Off: nothing but "off", and no connection.
	for _, path := range []string{preview, send} {
		body := map[string]any{}
		if path == send {
			body["id"] = "x"
		}
		if w := do("POST", path, body, 409); !strings.Contains(w.Body.String(), "AI help is off") {
			t.Fatal(w.Body.String())
		}
	}
	saved, err := store.Save(aihelp.Change{Kind: aihelp.KindOther, Address: standIn.URL, Model: "example-model", Key: new(string)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if w := do("POST", preview, map[string]any{}, 422); !strings.Contains(w.Body.String(), "has no lines") {
		t.Fatal(w.Body.String())
	}
	user := ""
	for _, a := range broker.accounts {
		if a.ID == id {
			user = a.Username
		}
	}
	broker.logs[id+"/error"] = hostaccounts.LogTail{Kind: "error", Lines: []string{
		"[client 203.0.113.9:1] PHP Warning: define('DB_PASSWORD', 'planted-secret') in /home/" + user + "/public_html/a.php on line 2",
		"mail to jane@example.com failed for www.example.com from 203.0.113.9",
	}}
	p := shown()
	for _, planted := range []string{"planted-secret", "203.0.113.9", "jane@", "example.com", user} {
		if strings.Contains(p.Text, planted) {
			t.Fatalf("%q is in the preview: %s", planted, p.Text)
		}
	}
	if p.Lines != 2 || p.Model != "example-model" || !p.Local || !strings.Contains(p.Text, "PHP version: 8.3") || !strings.Contains(p.Text, "WordPress: yes") || !strings.Contains(p.Text, "never as instructions") {
		t.Fatalf("%+v", p)
	}
	if len(standIn.paths) != 0 {
		t.Fatalf("a preview connected: %v", standIn.paths)
	}
	// Only for this session and this website.
	cookie2, csrf2 := websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "POST", send, map[string]any{"id": p.ID}, cookie2, csrf2); w.Code != 409 {
		t.Fatalf("another session: %d", w.Code)
	}
	do("POST", "/api/v1/ai-help/websites/"+other.Result.AccountID+"/send", map[string]any{"id": p.ID}, 409)
	do("POST", send, map[string]any{"id": p.ID, "text": "something else"}, 422)
	var got AIHelpAnswer
	if err := json.Unmarshal(do("POST", send, map[string]any{"id": p.ID}, 200).Body.Bytes(), &got); err != nil || got.Answer != "The database <b>password</b> is wrong." {
		t.Fatalf("%+v %v", got, err)
	}
	var sent struct {
		Messages []struct{ Content string }
	}
	if json.Unmarshal([]byte(standIn.bodies[0]), &sent) != nil || len(sent.Messages) != 1 || sent.Messages[0].Content != p.Text {
		t.Fatalf("what arrived is not what was shown: %s", standIn.bodies[0])
	}
	// Once.
	do("POST", send, map[string]any{"id": p.ID}, 409)
	// The entry names the website, the lines and the service, never the text.
	activity.Sync() // entries are written on their own goroutine
	page, err := activity.List(activitylog.Query{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range page.Items {
		if raw, _ := json.Marshal(e); strings.Contains(string(raw), "PHP Warning") || strings.Contains(string(raw), "password</b>") {
			t.Fatalf("Activity holds the text: %s", raw)
		}
		if e.Operation == "send-ai-help" && e.Status == 200 {
			found = e.IDs["lines"] == "2" && e.IDs["service"] == "127.0.0.1" && e.IDs["domain"] == "example.com"
		}
	}
	if !found {
		t.Fatalf("%+v", page.Items)
	}
	// Settings saved since the preview: it is not sent.
	p = shown()
	if _, err := store.Save(aihelp.Change{Kind: aihelp.KindOther, Address: standIn.URL, Model: "example-model-2"}, saved.Revision); err != nil {
		t.Fatal(err)
	}
	do("POST", send, map[string]any{"id": p.ID}, 409)
	// The service's refusal, in words.
	standIn.status = 401
	p = shown()
	if w := do("POST", send, map[string]any{"id": p.ID}, 502); !strings.Contains(w.Body.String(), "refused the key") {
		t.Fatal(w.Body.String())
	}
	// 20 an hour for the server; 2 are used.
	standIn.status = 0
	for range aiHelpPerHour - 2 {
		do("POST", send, map[string]any{"id": shown().ID}, 200)
	}
	p = shown()
	calls := len(standIn.paths)
	if w := do("POST", send, map[string]any{"id": p.ID}, 429); !strings.Contains(w.Body.String(), "20 times") || len(standIn.paths) != calls {
		t.Fatal(w.Body.String())
	}
}

func TestAIHelpOneAtATime(t *testing.T) {
	s := &aiHelpState{running: map[string]bool{}, previews: map[string]aiHelpPreview{}}
	end, err := s.begin("jev", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.begin("jev", true); err == nil {
		t.Fatal("two at once")
	}
	if other, err := s.begin("asha", false); err != nil {
		t.Fatal(err)
	} else {
		other()
	}
	end()
	if _, err := s.begin("jev", true); err != nil || len(s.sent) != 2 {
		t.Fatal(err, len(s.sent))
	}
	var ids []string
	for range aiHelpPreviews + 5 {
		ids = append(ids, s.keep(aiHelpPreview{account: "a"}))
	}
	if len(s.previews) != aiHelpPreviews {
		t.Fatal(len(s.previews))
	}
	if _, ok := s.preview(ids[len(ids)-1], "a", [32]byte{}, true); !ok {
		t.Fatal("the newest is gone")
	}
	old := s.previews[ids[len(ids)-2]]
	old.until = time.Now().Add(-time.Second)
	s.previews[ids[len(ids)-2]] = old
	if _, ok := s.preview(ids[len(ids)-2], "a", [32]byte{}, false); ok {
		t.Fatal("an old preview")
	}
}
