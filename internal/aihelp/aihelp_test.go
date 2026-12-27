package aihelp

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

const secret = "test-key-not-real-0123456789"

func ptr(s string) *string { return &s }

func open(t *testing.T) *Store {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "aihelp"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStore(t *testing.T) {
	s := open(t)
	if got, err := s.Read(); err != nil || got.On() || got.Revision != 0 {
		t.Fatalf("new store %+v %v", got.View(), err)
	}
	saved, err := s.Save(Change{Kind: KindOther, Address: "https://ai.example.test/v1/", Model: "example-model", Key: ptr(secret)}, 0)
	if err != nil || saved.Address != "https://ai.example.test" || saved.Revision != 1 {
		t.Fatalf("%+v %v", saved.View(), err)
	}
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info.Mode(), err)
	}
	if raw, _ := json.Marshal(saved.View()); strings.Contains(string(raw), secret) {
		t.Fatal("the view holds the key")
	}
	// Kept while the service and its address stay the same.
	if got, err := s.Save(Change{Kind: KindOther, Address: "https://ai.example.test", Model: "another"}, 1); err != nil || got.Key != secret {
		t.Fatalf("%v", err)
	}
	for _, c := range []Change{
		{Kind: KindOther, Address: "https://evil.example.test", Model: "example-model"},
		{Kind: KindOther, Address: "https://ai.example.test:8443", Model: "example-model"},
		{Kind: KindClaude, Model: "example-model"},
	} {
		var f *FieldError
		if _, err := s.Save(c, 2); !errors.As(err, &f) || f.Field != "key" {
			t.Errorf("%+v kept the key: %v", c, err)
		}
		if got, err := s.Connection(c); err == nil || got.Key != "" {
			t.Errorf("%+v would connect with the saved key", c)
		}
	}
	// Another address with no key at all, said so.
	if got, err := s.Save(Change{Kind: KindOther, Address: "http://127.0.0.1:11434", Model: "example-model", Key: ptr("")}, 2); err != nil || got.Key != "" || !got.Local() {
		t.Fatalf("%+v %v", got.View(), err)
	}
	if _, err := s.Save(Change{Kind: KindClaude, Model: "example-model", Key: ptr(secret)}, 2); !errors.Is(err, ErrStale) {
		t.Fatalf("%v", err)
	}
	got, err := s.Save(Change{Kind: KindClaude, Address: "https://ignored.example.test", Model: "example-model", Key: ptr(secret)}, 3)
	if err != nil || got.Address != "" || got.Host() != "api.anthropic.com" || got.Local() || got.Service() != "Claude (Anthropic)" {
		t.Fatalf("%+v %v", got.View(), err)
	}
	if err := os.WriteFile(s.Path()+".tmp-left", []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	off, err := s.TurnOff(4)
	if err != nil || off.On() || off.Key != "" || off.Revision != 5 {
		t.Fatalf("%+v %v", off.View(), err)
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(s.Path()), "*"))
	for _, f := range files {
		if raw, _ := os.ReadFile(f); strings.Contains(string(raw), secret) {
			t.Errorf("%s still holds the key", f)
		}
	}
	// A damaged file is not "off".
	for _, raw := range []string{"{", `{"version":2}`, `{"version":1,"kind":"claude","key":"","model":"m","revision":1,"address":""}`, `{"version":1,"other":1}`} {
		if err := os.WriteFile(s.Path(), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", raw, err)
		}
		if _, err := s.TurnOff(0); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: turned off over it: %v", raw, err)
		}
	}
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"https://AI.example.test":            "https://ai.example.test",
		"https://ai.example.test/api/v1/":    "https://ai.example.test/api",
		" http://127.0.0.1:11434/v1 ":        "http://127.0.0.1:11434",
		"http://localhost:1234":              "http://localhost:1234",
		"http://[::1]:5000":                  "http://[::1]:5000",
		"http://ai.example.test":             "",
		"http://10.0.0.5:11434":              "",
		"ftp://ai.example.test":              "",
		"https://user:pw@ai.example.test":    "",
		"https://ai.example.test/?k=v":       "",
		"https://ai.example.test/#x":         "",
		"https://ai.example.test:99999":      "",
		"https://":                           "",
		"ai.example.test":                    "",
		"https://ai.example.test/%2e%2e/x":   "",
		"https://ai.example.test/a b":        "",
		"https://xn--bcher-kva.example.test": "https://xn--bcher-kva.example.test",
	} {
		got, err := address(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

func TestGuard(t *testing.T) {
	users := func(context.Context) ([]int, error) { return []int{os.Getuid()}, nil }
	nobody := func(context.Context) ([]int, error) { return []int{-1}, nil }
	c := &Client{DeniedPorts: []int{9999}, SiteUsers: nobody}
	other, claude := Settings{Kind: KindOther}, Settings{Kind: KindClaude}
	check := func(s Settings, plain bool, at string) error {
		return c.guard(context.Background(), s, plain)("tcp", at, nil)
	}
	for _, at := range []string{"127.0.0.1:11434", "[::1]:1234"} {
		if err := check(other, true, at); err != nil {
			t.Errorf("%s: %v", at, err)
		}
		if err := check(claude, false, at); err == nil {
			t.Errorf("Claude's address may not be loopback: %s", at)
		}
	}
	for _, port := range []string{"22", "25", "53", "80", "443", "993", "3306", "7080", "8080", "8082", "8090", "8443", "8444", "18053", "18054", "9999"} {
		if err := check(other, true, "127.0.0.1:"+port); !errors.Is(err, ErrPort) {
			t.Errorf("port %s: %v", port, err)
		}
	}
	for _, at := range []string{"169.254.169.254:80", "[fd00:ec2::254]:443", "0.0.0.0:11434", "224.0.0.1:11434"} {
		if err := check(other, false, at); err == nil {
			t.Errorf("%s was allowed", at)
		}
	}
	if err := check(other, true, "203.0.113.5:11434"); err == nil {
		t.Error("plain http beyond loopback")
	}
	if err := check(claude, false, "203.0.113.5:443"); err != nil {
		t.Errorf("%v", err)
	}
	// A website's program that listens on the port.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := os.Stat("/proc/net/tcp"); err != nil {
		t.Skip("no /proc/net/tcp")
	}
	if err := check(other, true, l.Addr().String()); err != nil {
		t.Errorf("an admin's program: %v", err)
	}
	c.SiteUsers = users
	if err := check(other, true, l.Addr().String()); !errors.Is(err, ErrPort) {
		t.Errorf("a website's program: %v", err)
	}
	c.SiteUsers = func(context.Context) ([]int, error) { return nil, errors.New("no broker") }
	if err := check(other, true, l.Addr().String()); !errors.Is(err, ErrPort) {
		t.Errorf("accounts unknown: %v", err)
	}
}

func TestListeners(t *testing.T) {
	table := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:2CAA 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 1 1
   1: 00000000:2CAA 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 2 1
   2: 0100007F:2CAA 0100007F:D000 01 00000000:00000000 00:00000000 00000000  1002        0 3 1
   3: 0100007F:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000    99        0 4 1
`
	for from, want := range map[int][]int{0: {1001, 0}, 0xD000: {1001, 0, 1002}, 0xD001: {1001, 0}} {
		got, err := listeners(strings.NewReader(table), 0x2CAA, from)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("from %d: %v %v", from, got, err)
		}
	}
}

// A website's program that has the port once the connection stands gets
// neither the key nor the text, also when it stopped listening by then.
func TestPortTakenInBetween(t *testing.T) {
	if _, err := os.Stat("/proc/net/tcp"); err != nil {
		t.Skip("no /proc/net/tcp")
	}
	mine := func(context.Context) ([]int, error) { return []int{os.Getuid()}, nil }

	// The first look finds a program that may be there, the second does not.
	f := &fake{answer: `{"choices":[{"message":{"content":"x"}}]}`}
	server := httptest.NewServer(f)
	defer server.Close()
	looks := 0
	c := &Client{SiteUsers: func(ctx context.Context) ([]int, error) {
		if looks++; looks == 1 {
			return nil, nil
		}
		return mine(ctx)
	}}
	_, err := c.Ask(context.Background(), Settings{Kind: KindOther, Address: server.URL, Key: "not-a-real-key", Model: "m"}, "the log")
	var failed *Error
	if !errors.As(err, &failed) || failed.Kind != ErrorPort || looks != 2 || len(f.got) != 0 {
		t.Fatalf("%v after %d looks, %d requests", err, looks, len(f.got))
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	conn, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	port, from := l.Addr().(*net.TCPAddr).Port, conn.LocalAddr().(*net.TCPAddr).Port
	c.SiteUsers = mine
	if err := c.listener(context.Background(), port, from); !errors.Is(err, ErrPort) {
		t.Errorf("not taken yet: %v", err)
	}
	taken, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	l.Close()
	if err := c.listener(context.Background(), port, 0); err != nil {
		t.Fatalf("nobody listens any more: %v", err)
	}
	if err := c.listener(context.Background(), port, from); !errors.Is(err, ErrPort) {
		t.Errorf("taken, and no longer listening: %v", err)
	}
}

// fake is a stand-in service.
type fake struct {
	status int
	answer string
	got    []*http.Request
	bodies []string
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.got, f.bodies = append(f.got, r), append(f.bodies, string(raw))
	if f.status != 0 {
		w.WriteHeader(f.status)
	}
	io.WriteString(w, f.answer)
}

func keys(t *testing.T, body string) []string {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	var out []string
	for k := range v {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestClaude(t *testing.T) {
	f := &fake{}
	server := httptest.NewTLSServer(f)
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	c := &Client{claude: server.URL, roots: roots}
	s := Settings{Kind: KindClaude, Key: secret, Model: "example-model"}
	ctx := context.Background()

	f.answer = `{"data":[{"id":"example-model","new_field":1},{"id":"example-model-2"}],"has_more":false}`
	models, err := c.Models(ctx, s)
	if err != nil || !slices.Equal(models, []string{"example-model", "example-model-2"}) {
		t.Fatalf("%v %v", models, err)
	}
	r := f.got[0]
	if r.URL.String() != "/v1/models?limit=1000" || r.Header.Get("x-api-key") != secret || r.Header.Get("anthropic-version") != "2026-10-21" || r.Header.Get("Authorization") != "" {
		t.Fatalf("%s %v", r.URL, r.Header)
	}

	f.answer = `{"content":[{"type":"thinking","thinking":"hidden"},{"type":"text","text":"The database\u202e password"},{"type":"something_new"},{"type":"text","text":" is wrong."}],"stop_reason":"end_turn","extra":true}`
	a, err := c.Ask(ctx, s, "the text")
	if err != nil || a.Text != "The database password is wrong." || a.Cut {
		t.Fatalf("%+v %v", a, err)
	}
	r = f.got[1]
	if r.URL.Path != "/v1/messages" || r.Header.Get("content-type") != "application/json" {
		t.Fatalf("%s %v", r.URL, r.Header)
	}
	if !slices.Equal(keys(t, f.bodies[1]), []string{"max_tokens", "messages", "model"}) || !strings.Contains(f.bodies[1], `"content":"the text"`) {
		t.Fatalf("%s", f.bodies[1])
	}

	for _, c2 := range []struct{ answer, kind string }{
		{`{"content":[],"stop_reason":"refusal"}`, ErrorRefused},
		{`{"content":[{"type":"thinking"}],"stop_reason":"max_tokens"}`, ErrorTooLong},
		{`{"content":[],"stop_reason":"end_turn"}`, ErrorReply},
		{`<html>`, ErrorReply},
	} {
		f.answer = c2.answer
		var e *Error
		if _, err := c.Ask(ctx, s, "x"); !errors.As(err, &e) || e.Kind != c2.kind {
			t.Errorf("%s: %v", c2.answer, err)
		}
	}
	f.answer = `{"content":[{"type":"text","text":"` + strings.Repeat("é", maxAnswerBytes) + `"}],"stop_reason":"max_tokens"}`
	if a, err := c.Ask(ctx, s, "x"); err != nil || !a.Cut || len(a.Text) > maxAnswerBytes {
		t.Fatalf("%d %v %v", len(a.Text), a.Cut, err)
	}
}

func TestOtherServiceAndErrors(t *testing.T) {
	f := &fake{}
	server := httptest.NewServer(f)
	defer server.Close()
	c := &Client{}
	s := Settings{Kind: KindOther, Address: server.URL, Key: secret, Model: "example-model"}
	ctx := context.Background()

	f.answer = `{"object":"list","data":[{"id":"example-model","object":"model"}]}`
	if models, err := c.Models(ctx, s); err != nil || len(models) != 1 {
		t.Fatalf("%v %v", models, err)
	}
	if r := f.got[0]; r.URL.String() != "/v1/models" || r.Header.Get("Authorization") != "Bearer "+secret || r.Header.Get("x-api-key") != "" {
		t.Fatalf("%s %v", r.URL, r.Header)
	}
	f.answer = `{"choices":[{"message":{"role":"assistant","content":"<b>check</b> the file"},"finish_reason":"stop"}]}`
	a, err := c.Ask(ctx, s, "the text")
	if err != nil || a.Text != "<b>check</b> the file" {
		t.Fatalf("%+v %v", a, err)
	}
	if f.got[1].URL.Path != "/v1/chat/completions" || !slices.Equal(keys(t, f.bodies[1]), []string{"max_completion_tokens", "messages", "model"}) {
		t.Fatalf("%s", f.bodies[1])
	}
	s.Key = ""
	f.got = nil
	if _, err := c.Ask(ctx, s, "x"); err != nil || f.got[0].Header.Get("Authorization") != "" {
		t.Fatalf("%v", err)
	}
	s.Key = secret

	f.answer = `{"choices":[{"message":{"content":null,"refusal":"no"},"finish_reason":"stop"}]}`
	var e *Error
	if _, err := c.Ask(ctx, s, "x"); !errors.As(err, &e) || e.Kind != ErrorRefused {
		t.Fatalf("%v", err)
	}
	echo := secret + " " + base64.StdEncoding.EncodeToString([]byte(secret)) + " " + secret[:6] + "****" + secret[len(secret)-4:]
	for status, kind := range map[int]string{401: ErrorKey, 403: ErrorKey, 402: ErrorCredit, 429: ErrorBusy, 529: ErrorBusy, 404: ErrorModel, 500: ErrorReply, 302: ErrorReply} {
		f.status, f.answer = status, `{"error":{"type":"x","message":"Bad key `+echo+` `+strings.Repeat("long ", 200)+`"}}`
		if _, err := c.Ask(ctx, s, "x"); !errors.As(err, &e) || e.Kind != kind {
			t.Fatalf("%d: %v", status, err)
		}
		for _, piece := range []string{secret, secret[:8], secret[len(secret)-6:], base64.StdEncoding.EncodeToString([]byte(secret))[:12]} {
			if strings.Contains(e.Technical, piece) {
				t.Fatalf("%d: the key is in %q", status, e.Technical)
			}
		}
		if len(e.Technical) > 500 || !strings.Contains(e.Technical, "HTTP "+strconv.Itoa(status)) {
			t.Fatalf("%q", e.Technical)
		}
	}
	f.status, f.answer = 429, `{"error":{"code":"insufficient_quota","message":"pay"}}`
	if _, err := c.Ask(ctx, s, "x"); !errors.As(err, &e) || e.Kind != ErrorCredit {
		t.Fatalf("%v", err)
	}
	s.Address = "http://127.0.0.1:1"
	if _, err := c.Ask(ctx, s, "x"); !errors.As(err, &e) || e.Kind != ErrorPort {
		t.Fatalf("%v", err)
	}
}

func TestNoRedirectAndTLSChecked(t *testing.T) {
	var reached atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Store(true) }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	c := &Client{}
	_, err := c.Models(context.Background(), Settings{Kind: KindOther, Address: redirect.URL, Key: secret})
	var e *Error
	if !errors.As(err, &e) || reached.Load() || !strings.Contains(e.Technical, "redirect") {
		t.Fatalf("%v %v", err, reached.Load())
	}
	selfSigned := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Store(true) }))
	defer selfSigned.Close()
	if _, err := c.Models(context.Background(), Settings{Kind: KindOther, Address: selfSigned.URL}); !errors.As(err, &e) || e.Kind != ErrorUnreachable || reached.Load() {
		t.Fatalf("%v", err)
	}
}
