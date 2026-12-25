package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/api"
	"sifruno/internal/operator"
)

// The command signs in with the access key, says in plain words why there is
// nothing to reset, and prints nothing that looks like a link.
func TestAdminResetCommandRefusals(t *testing.T) {
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	op, err := operator.Open(filepath.Join(state, "operator"))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	server.Config.Handler = api.New(api.Options{Operator: op, AllowedOrigins: []string{base}})
	server.Start()
	defer server.Close()
	admin := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := run(append([]string{"--state", state, "--panel-url", base, "admin"}, args...), &out, &out)
		return out.String(), err
	}
	out, err := admin("reset", "--username", "admin")
	if err == nil || !strings.Contains(err.Error(), "no admin yet") || out != "" {
		t.Fatalf("no admin: %q %v", out, err)
	}
	for _, args := range [][]string{{}, {"reset"}, {"reset", "--username", "../session"}, {"delete", "--username", "admin"}} {
		if out, err := admin(args...); err == nil || !strings.Contains(err.Error(), "usage: ") || out != "" {
			t.Fatalf("%v: %q %v", args, out, err)
		}
	}
}

// A reset prints the link once, with the way to open it when the panel has no
// HTTPS address, and the session it used is signed out.
func TestAdminResetCommandPrintsTheLink(t *testing.T) {
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(state, "operator"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "operator", "access.key"), []byte(strings.Repeat("k", 43)), 0600); err != nil {
		t.Fatal(err)
	}
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/v1/session/login":
			w.Write([]byte(`{"authenticated":true,"csrf_token":"c"}`))
		case "/api/v1/session/admins/root.admin/reset":
			w.Write([]byte(`{"username":"root.admin","setup_link":"/setup#the-secret","expires_at":"2030-01-02T03:04:05Z"}`))
		default:
			w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()
	var out bytes.Buffer
	if err := run([]string{"--state", state, "--panel-url", server.URL, "admin", "reset", "--username", "root.admin"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	port := server.URL[strings.LastIndex(server.URL, ":")+1:]
	for _, want := range []string{server.URL + "/setup#the-secret", "ssh -L " + port + ":127.0.0.1:" + port + " root@SERVER", "2030-01-02 03:04 UTC", "root.admin"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Count(out.String(), "the-secret") != 1 || len(seen) != 3 || seen[2] != "POST /api/v1/session/logout" {
		t.Fatalf("requests %v", seen)
	}
}
