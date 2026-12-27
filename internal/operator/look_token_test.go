package operator

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLookTokenAllowsOneReading(t *testing.T) {
	if !scopeAllows(scopeLook, "GET", "/api/v1/look") {
		t.Fatal("a look token is refused the reading it is for")
	}
	site := "/api/v1/websites/sites/" + scopeAccount
	for _, route := range []struct{ method, path string }{
		{"HEAD", "/api/v1/look"}, {"POST", "/api/v1/look"}, {"GET", "/api/v1/look/"}, {"GET", "/api/v1/look/x"}, {"GET", "/api/v1//look"},
		{"GET", "/api/v1/server"}, {"GET", "/api/v1/websites/sites"}, {"GET", site}, {"POST", site + "/state"}, {"GET", "/openapi.json"},
		{"GET", "/api/v1/session/tokens"}, {"GET", "/api/v1/accounts"}, {"GET", "/api/v1/servers"},
	} {
		if scopeAllows(scopeLook, route.method, route.path) {
			t.Errorf("%s %s allowed for a look token", route.method, route.path)
		}
	}
	if scopeAllows("unknown", "GET", "/api/v1/look") {
		t.Error("a scope nobody knows was allowed")
	}
}

// A release from before look tokens refuses tokens.json when it names a scope
// it does not know, and does not start. So a look token is not in that file.
func TestLookTokenIsKeptInItsOwnFile(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	m, h, cookie, s := tokenFixture(t, &now)
	script := createToken(t, h, cookie, s.CSRFToken, `{"name":"Script"}`)
	look := createToken(t, h, cookie, s.CSRFToken, `{"name":"Head office","scope":"look"}`)
	if look.Scope != scopeLook {
		t.Fatalf("scope %q", look.Scope)
	}
	read := func(name string) tokenFile {
		t.Helper()
		info, err := os.Stat(filepath.Join(m.dir, name))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("%s: %v %v", name, info, err)
		}
		raw, _ := os.ReadFile(filepath.Join(m.dir, name))
		var f tokenFile
		if json.Unmarshal(raw, &f) != nil || strings.Contains(string(raw), look.Token) {
			t.Fatalf("%s: %s", name, raw)
		}
		return f
	}
	if f := read(tokensFile); len(f.Tokens) != 1 || f.Tokens[0].ID != script.ID {
		t.Fatalf("tokens.json, which an older release reads: %+v", f.Tokens)
	}
	if f := read(lookTokensFile); len(f.Tokens) != 1 || f.Tokens[0].ID != look.ID {
		t.Fatalf("look-tokens.json: %+v", f.Tokens)
	}

	// Both are there after a restart, and the list names both.
	m2, err := Open(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	m2.now = m.now
	mux := http.NewServeMux()
	m2.Register(mux)
	mux.HandleFunc("/api/v1/look", func(w http.ResponseWriter, r *http.Request) {
		if p, ok := m2.AuthorizePrincipal(w, r, false); ok {
			writeJSON(w, map[string]bool{"look": p.LookToken})
		}
	})
	for token, want := range map[string]string{look.Token: `"look":true`, script.Token: `"look":false`} {
		if w := bearer(mux, "GET", "/api/v1/look", token); w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("after a restart: %d %s", w.Code, w.Body.String())
		}
	}
	if w := bearer(mux, "GET", "/probe", look.Token); w.Code == 200 {
		t.Fatal("a look token reached another route")
	}

	// An older release writes a token of the same name: the panel still
	// starts.
	old := read(tokensFile)
	old.Tokens[0].Name = "Head office"
	if err := saveTokenFile(m.dir, old, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(m.dir); err != nil {
		t.Fatalf("the same name in both files stopped the panel: %v", err)
	}

	// Revoking the look token empties its file and leaves the other.
	if w := opRequest(h, "POST", tokensPath+"/"+look.ID+"/revoke", `{}`, cookie, s.CSRFToken); w.Code != 200 {
		t.Fatalf("revoke: %d %s", w.Code, w.Body.String())
	}
	if len(read(lookTokensFile).Tokens) != 0 || len(read(tokensFile).Tokens) != 1 {
		t.Fatal("revoke wrote the wrong file")
	}

	// A look token written into the other file, or another in this one, is
	// not a file the panel wrote.
	for name, scope := range map[string]string{tokensFile: scopeLook, lookTokensFile: scopeAdmin} {
		f := read(tokensFile)
		f.Tokens[0].Scope = scope
		raw, _ := json.Marshal(f)
		if err := os.WriteFile(filepath.Join(m.dir, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadTokens(m.dir); err == nil {
			t.Errorf("a %s token in %s was accepted", scope, name)
		}
		if err := saveTokenFile(m.dir, old, name == lookTokensFile); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(m.dir, lookTokensFile))
	}
}
