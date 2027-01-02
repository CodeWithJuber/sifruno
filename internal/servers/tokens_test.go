package servers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var manageTestToken = "sfr_" + strings.Repeat("M", 43)

// managedStore has two servers; the first one has a second token.
func managedStore(t *testing.T) (*Store, Saved) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "servers"))
	if err != nil {
		t.Fatal(err)
	}
	for i, at := range []string{"https://one.example.com", "https://two.example.com"} {
		if _, err := s.Add(Change{Address: at, Token: &testToken}, uint64(i)); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetManage(saved.Servers[0].ID, " "+manageTestToken+"\n", saved.Revision); err != nil {
		t.Fatal(err)
	}
	return s, saved
}

func TestManageTokenIsKeptApart(t *testing.T) {
	s, saved := managedStore(t)
	one, two := saved.Servers[0], saved.Servers[1]
	m, err := s.Managed(one.ID)
	if err != nil || m.Token != manageTestToken || m.Address != one.Address || m.Host() != "one.example.com" {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := s.Managed(two.ID); !errors.Is(err, ErrNoManage) {
		t.Fatalf("the other server: %v", err)
	}
	if _, err := s.Managed(strings.Repeat("0", 32)); !errors.Is(err, ErrMissing) {
		t.Fatalf("no such server: %v", err)
	}
	if ids, err := s.ManagedIDs(); err != nil || len(ids) != 1 || !ids[one.ID] {
		t.Fatalf("%v %v", ids, err)
	}
	if now, err := s.Read(); err != nil || now.Revision != saved.Revision {
		t.Fatalf("the list changed: %+v %v", now, err)
	}
	info, err := os.Stat(s.ManagePath())
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("%v %v", info, err)
	}

	var bad *FieldError
	for name, c := range map[string]struct {
		id, token string
		revision  uint64
		want      error
	}{
		"old list":  {one.ID, manageTestToken, saved.Revision - 1, ErrStale},
		"no server": {strings.Repeat("0", 32), manageTestToken, saved.Revision, ErrMissing},
	} {
		if err := s.SetManage(c.id, c.token, c.revision); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, token := range []string{"", "sfr_short", testToken} {
		if err := s.SetManage(one.ID, token, saved.Revision); !errors.As(err, &bad) || bad.Field != "token" || strings.Contains(err.Error(), "sfr_A") {
			t.Errorf("%q: %v", token, err)
		}
	}

	// A new name keeps it; removing it leaves the list.
	if saved, err = s.Change(one.ID, Change{Name: "Desk", Address: one.Address}, saved.Revision); err != nil {
		t.Fatal(err)
	}
	if m, err := s.Managed(one.ID); err != nil || m.Name != "Desk" {
		t.Fatalf("after a new name: %+v %v", m, err)
	}
	if err := s.RemoveManage(one.ID, saved.Revision-1); !errors.Is(err, ErrStale) {
		t.Fatalf("old list: %v", err)
	}
	if err := s.RemoveManage(one.ID, saved.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.ManagePath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file stays: %v", err)
	}
	if now, err := s.Read(); err != nil || len(now.Servers) != 2 {
		t.Fatalf("%+v %v", now, err)
	}
}

// The second token goes with its server and with the address it is for.
func TestManageTokenGoesWithItsServer(t *testing.T) {
	for name, change := range map[string]func(*Store, string, uint64) (Saved, error){
		"removed": func(s *Store, id string, revision uint64) (Saved, error) { return s.Remove(id, revision) },
		"moved": func(s *Store, id string, revision uint64) (Saved, error) {
			return s.Change(id, Change{Address: "https://new.example.com", Token: &testToken}, revision)
		},
	} {
		s, saved := managedStore(t)
		if _, err := change(s, saved.Servers[0].ID, saved.Revision); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := s.Managed(saved.Servers[0].ID); err == nil {
			t.Errorf("%s: still managed", name)
		}
		if raw, _ := os.ReadFile(s.ManagePath()); strings.Contains(string(raw), "sfr_") {
			t.Errorf("%s: the token is still saved", name)
		}
	}
}

// A damaged file is never read as there being no token. It stops what would
// have to change it, and nothing else.
// The second token goes first. When the list cannot be written after it, the
// error says so: "nothing was changed" would be untrue.
func TestADroppedTokenIsToldWhenTheListIsNotSaved(t *testing.T) {
	s, saved := managedStore(t)
	s.rename = func(from, to string) error {
		if filepath.Base(to) == fileName {
			return errors.New("no space")
		}
		return os.Rename(from, to)
	}
	one, two := saved.Servers[0], saved.Servers[1]
	if _, err := s.Remove(two.ID, saved.Revision); err == nil || errors.Is(err, ErrTokenDropped) {
		t.Errorf("a server without a second token: %v", err)
	}
	if _, err := s.Change(one.ID, Change{Name: "New name", Address: one.Address}, saved.Revision); err == nil || errors.Is(err, ErrTokenDropped) {
		t.Errorf("the same address: %v", err)
	}
	if _, err := s.Managed(one.ID); err != nil {
		t.Errorf("its token: %v", err)
	}
	if _, err := s.Remove(one.ID, saved.Revision); !errors.Is(err, ErrTokenDropped) {
		t.Errorf("a server with one: %v", err)
	}
	if now, err := s.Read(); err != nil || len(now.Servers) != 2 || now.Revision != saved.Revision {
		t.Errorf("%+v %v", now, err)
	}
	if _, err := s.Managed(one.ID); !errors.Is(err, ErrNoManage) {
		t.Errorf("its token is still used: %v", err)
	}
}

func TestDamagedManageFile(t *testing.T) {
	s, saved := managedStore(t)
	id := saved.Servers[0].ID
	good, err := os.ReadFile(s.ManagePath())
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]string{"cut": string(good[:20]), "empty": "", "extra": string(good) + "{}", "field": `{"version":1,"tokens":[],"x":1}`,
		"address": strings.Replace(string(good), "https://", "http://", 1), "version": strings.Replace(string(good), `"version":1`, `"version":2`, 1)} {
		if err := os.WriteFile(s.ManagePath(), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if s, err = Open(filepath.Dir(s.Path())); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Managed(id); !errors.Is(err, ErrManageUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
		if err := s.SetManage(id, manageTestToken, saved.Revision); !errors.Is(err, ErrManageUnreadable) {
			t.Errorf("%s, save: %v", name, err)
		}
		if _, err := s.Remove(id, saved.Revision); !errors.Is(err, ErrManageUnreadable) {
			t.Errorf("%s, remove: %v", name, err)
		}
		if now, err := s.Read(); err != nil || len(now.Servers) != 2 || now.Revision != saved.Revision {
			t.Errorf("%s, list: %+v %v", name, now, err)
		}
	}
	if saved, err = s.Change(id, Change{Name: "Desk", Address: saved.Servers[0].Address}, saved.Revision); err != nil {
		t.Errorf("a new name: %v", err)
	}
}

// What v0.9.7 does with this release's folder: it reads servers.json with
// exactly these fields and refuses any other. It knows nothing of the second
// tokens, and may move or remove a server meanwhile.
func TestAnOlderReleaseReadsTheListAndMayChangeIt(t *testing.T) {
	s, saved := managedStore(t)
	type oldServer struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Address string `json:"address"`
		Token   string `json:"token"`
	}
	var old struct {
		Version  int         `json:"version"`
		Revision uint64      `json:"revision"`
		Servers  []oldServer `json:"servers"`
	}
	raw, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(&old); err != nil || old.Version != 1 || len(old.Servers) != 2 || old.Servers[0].Token != testToken {
		t.Fatalf("%+v %v", old, err)
	}
	if _, err := d.Token(); err != io.EOF {
		t.Fatal(err)
	}
	// It gives the first server another address.
	old.Servers[0].Address = "https://elsewhere.example.com"
	old.Revision++
	body, _ := json.Marshal(old)
	if err := os.WriteFile(s.Path(), body, 0600); err != nil {
		t.Fatal(err)
	}
	// Even before a restart the token is not used for that address.
	if _, err := s.Managed(saved.Servers[0].ID); !errors.Is(err, ErrNoManage) {
		t.Fatalf("used for another address: %v", err)
	}
	if s, err = Open(filepath.Dir(s.Path())); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(s.ManagePath()); strings.Contains(string(raw), "sfr_") {
		t.Fatal("the token of an address that is gone is still saved")
	}
	if now, err := s.Read(); err != nil || now.Revision != saved.Revision+1 {
		t.Fatalf("%+v %v", now, err)
	}
}

func TestOpenRemovesAHalfWrittenManageFile(t *testing.T) {
	s, saved := managedStore(t)
	left := s.ManagePath() + ".tmp-1"
	if err := os.WriteFile(left, []byte(manageTestToken), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("it is still there: %v", err)
	}
	if _, err := s.Managed(saved.Servers[0].ID); err != nil {
		t.Errorf("the saved token: %v", err)
	}
}

func TestCheckTokenTakesWebsitesOnly(t *testing.T) {
	refusal := func(code, detail string) string {
		body, _ := json.Marshal(map[string]string{"error": code, "detail": detail})
		return string(body)
	}
	for name, c := range map[string]struct {
		status int
		body   string
		kind   string // "" is taken
	}{
		"websites only": {403, refusal("token_scope", "This API token cannot use this part of the panel API: its access is Websites only, which covers"), ""},
		"sign-in":       {403, refusal("token_scope", "its access is Websites and client sign-in, which covers"), "access"},
		"admin":         {403, refusal("token_not_look", "more access"), "access"},
		"look only":     {200, goodReading, "access"},
		"other words":   {403, refusal("token_scope", "no"), "access"},
		"older":         {403, refusal("token_not_allowed", "no"), "access"},
		"revoked":       {401, refusal("invalid_token", "no"), "token"},
		"not a panel":   {200 + 4, "", "answer"},
		"failing":       {500, manageTestToken, "answer"},
		"busy":          {429, "", "busy"},
	} {
		client, at := panel(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.RequestURI() != lookPath || r.Header.Get("Authorization") != "Bearer "+manageTestToken {
				t.Errorf("%s: %s %s", name, r.Method, r.URL)
			}
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		})
		got := client.CheckToken(context.Background(), Managed{View: View{Address: at}, Token: manageTestToken})
		switch {
		case c.kind == "" && got != nil:
			t.Errorf("%s: refused: %+v", name, got)
		case c.kind != "" && (got == nil || got.Kind != c.kind || got.Unknown || got.What == "" || got.Why == "" || got.Next == ""):
			t.Errorf("%s: %+v", name, got)
		case got != nil && strings.Contains(got.What+got.Why+got.Next+got.Technical, "sfr_"):
			t.Errorf("%s: the token is in the answer", name)
		}
		// Which access it has is what the admin has to know.
		if says := map[string]string{"sign-in": "sign a website's customer in", "admin": "everything an admin can", "look only": "only look", "older": "may run an older Sifruno"}[name]; says != "" && (got == nil || got.What != "This token has the wrong access" || !strings.Contains(got.Why, says)) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
