package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sifruno/internal/dbhost"
)

// dumpingDatabases is fakeDatabases with the download's part of dbhost.
type dumpingDatabases struct {
	*fakeDatabases
	broken   []string
	brokenIs error
	dumped   []string
	dump     func(ctx context.Context, w io.Writer) error
}

func (d *dumpingDatabases) BrokenViews(context.Context, string, string) ([]string, error) {
	return d.broken, d.brokenIs
}

func (d *dumpingDatabases) DumpDatabase(ctx context.Context, owner, name string, w io.Writer) error {
	d.dumped = append(d.dumped, owner+" "+name)
	return d.dump(ctx, w)
}

const alphaDownload = alphaDatabases + "/alpha_wp/download"

func downloadFixture(t *testing.T) (siteFixture, *dumpingDatabases) {
	t.Helper()
	f, db, broker := databasesFixture(t)
	d := &dumpingDatabases{fakeDatabases: db, dump: func(_ context.Context, w io.Writer) error {
		_, err := io.WriteString(w, "CREATE TABLE t (id int);\n")
		return err
	}}
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Databases: d, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, d
}

func startDownload(t *testing.T, f siteFixture, cookie *http.Cookie, csrf string) siteDatabaseDownloadBody {
	t.Helper()
	w := websiteRequest(f.handler, "POST", alphaDownload, map[string]string{}, cookie, csrf)
	var body siteDatabaseDownloadBody
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &body) != nil || !strings.HasPrefix(body.URL, alphaDownload+"?code=") {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	return body
}

func TestDownloadADatabaseOnce(t *testing.T) {
	f, d := downloadFixture(t)
	d.broken = []string{"old_view"}
	cookie, csrf := websiteSignIn(t, f)
	body := startDownload(t, f, cookie, csrf)
	if len(body.LeftOut) != 1 || body.LeftOut[0] != "old_view" || time.Until(body.ExpiresAt) > time.Minute {
		t.Fatalf("%+v", body)
	}
	if len(d.dumped) != 0 {
		t.Fatal("asking for the address wrote the database out")
	}
	w := websiteRequest(f.handler, "GET", body.URL, nil, cookie, "")
	file := "alpha_wp-" + time.Now().UTC().Format("2006-01-02") + ".sql.gz"
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/gzip" || !strings.Contains(w.Header().Get("Content-Disposition"), file) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	r, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := io.ReadAll(r); err != nil || string(text) != "CREATE TABLE t (id int);\n" {
		t.Fatalf("%q %v", text, err)
	}
	if strings.Join(d.dumped, ",") != "alpha alpha_wp" {
		t.Fatalf("dumped %q", d.dumped)
	}
	// The address is used up, and a second press ends the first one.
	if w := websiteRequest(f.handler, "GET", body.URL, nil, cookie, ""); w.Code != 404 || !strings.Contains(w.Body.String(), "used or is older") {
		t.Fatalf("again: %d %s", w.Code, w.Body.String())
	}
	first, second := startDownload(t, f, cookie, csrf), startDownload(t, f, cookie, csrf)
	if w := websiteRequest(f.handler, "GET", first.URL, nil, cookie, ""); w.Code != 404 {
		t.Fatalf("the first address: %d", w.Code)
	}
	if w := websiteRequest(f.handler, "GET", second.URL, nil, cookie, ""); w.Code != 200 {
		t.Fatalf("the second address: %d", w.Code)
	}
}

func TestDownloadRefusals(t *testing.T) {
	f, d := downloadFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	body := startDownload(t, f, cookie, csrf)
	code := strings.TrimPrefix(body.URL, alphaDownload)
	for name, c := range map[string]struct {
		method, path, csrf string
		cookie             *http.Cookie
		status             int
	}{
		"no session":               {"GET", body.URL, "", nil, 401},
		"no code":                  {"GET", alphaDownload, "", cookie, 422},
		"something else":           {"GET", body.URL + "&x=1", "", cookie, 422},
		"a code never given":       {"GET", alphaDownload + "?code=" + strings.Repeat("A", 32), "", cookie, 404},
		"another website's":        {"GET", alphaDatabases + "/beta_wp/download" + code, "", cookie, 404},
		"asked without CSRF":       {"POST", alphaDownload, "", cookie, 403},
		"asked for another's":      {"POST", alphaDatabases + "/beta_wp/download", csrf, cookie, 404},
		"asked for an unknown one": {"POST", alphaDatabases + "/alpha_none/download", csrf, cookie, 404},
	} {
		var sent any
		if c.method == "POST" {
			sent = map[string]string{}
		}
		if w := websiteRequest(f.handler, c.method, c.path, sent, c.cookie, c.csrf); w.Code != c.status {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	// A code is for the database and the login it was made for.
	other := &databaseDownloads{}
	now := time.Now()
	mine := databaseTicket{account: "a", name: "a_wp", login: "me", expires: now.Add(time.Minute)}
	given, _ := other.ticket(mine, now)
	for _, want := range []databaseTicket{{account: "b", name: "a_wp", login: "me"}, {account: "a", name: "a_shop", login: "me"}, {account: "a", name: "a_wp", login: "you"}} {
		if _, _, ok := other.begin(given, want, now); ok {
			t.Errorf("the code opened %+v", want)
		}
	}
	if _, _, ok := other.begin(given, mine, now.Add(time.Minute)); ok {
		t.Error("the code worked after its minute")
	}
	if len(d.dumped) != 0 {
		t.Fatalf("a refused request wrote out %q", d.dumped)
	}
	if !tokenRefusedSiteDatabase(alphaDownload) || tokenRefusedSiteDatabase(alphaDatabases+"/alpha_wp/delete") {
		t.Fatal("which paths an API token may not use")
	}

	d.brokenIs = dbhost.ErrUnavailable
	if w := websiteRequest(f.handler, "POST", alphaDownload, map[string]string{}, cookie, csrf); w.Code != 503 {
		t.Fatalf("no database server: %d %s", w.Code, w.Body.String())
	}
}

func TestDownloadsHaveRoomForThree(t *testing.T) {
	d := &databaseDownloads{}
	now := time.Now()
	begin := func(account string) (func(), string) {
		want := databaseTicket{account: account, name: "x", login: "me", expires: now.Add(time.Minute)}
		code, ok := d.ticket(want, now)
		if !ok {
			t.Fatal("no code")
		}
		end, busy, ok := d.begin(code, want, now)
		if !ok {
			t.Fatal("the code was refused")
		}
		return end, busy
	}
	end, _ := begin("a")
	if _, busy := begin("a"); busy != databaseDownloadRunning {
		t.Fatalf("a second for one website: %q", busy)
	}
	begin("b")
	begin("c")
	if _, busy := begin("d"); busy != databaseDownloadsBusy {
		t.Fatalf("a fourth: %q", busy)
	}
	end()
	if _, busy := begin("d"); busy != "" {
		t.Fatalf("after one ended: %q", busy)
	}
}

func TestADownloadThatFailsIsNeverAWholeFile(t *testing.T) {
	f, d := downloadFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	d.dump = func(context.Context, io.Writer) error {
		return errors.New("mariadb-dump: exit status 2: Got error: 1044")
	}
	// Nothing was sent yet: the reason is the answer.
	w := websiteRequest(f.handler, "GET", startDownload(t, f, cookie, csrf).URL, nil, cookie, "")
	if detail, technical := problemTexts(t, w); w.Code != 502 || !strings.Contains(detail, "did not start") || !strings.Contains(strings.Join(technical, " "), "1044") || w.Header().Get("Content-Disposition") != "" {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body.String())
	}
	// Part of it was sent: the connection breaks, over a real one.
	d.dump = func(_ context.Context, w io.Writer) error {
		junk := make([]byte, 1<<20)
		for i := range junk {
			junk[i] = byte(i * i >> 7)
		}
		for range 8 {
			if _, err := w.Write(junk); err != nil {
				return err
			}
		}
		return errors.New("lost connection")
	}
	path := startDownload(t, f, cookie, csrf).URL
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host, r.RemoteAddr = "127.0.0.1:8080", "127.0.0.1:14000"
		f.handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	r, _ := http.NewRequest("GET", server.URL+path, nil)
	r.AddCookie(cookie)
	answer, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	got, err := io.ReadAll(answer.Body)
	if answer.StatusCode != 200 || err == nil {
		t.Fatalf("%d, %d bytes, ended with %v: a browser would keep this as a whole file", answer.StatusCode, len(got), err)
	}
	// Its place is free again.
	d.dump = func(_ context.Context, w io.Writer) error {
		_, err := w.Write(bytes.Repeat([]byte("x"), 10))
		return err
	}
	if w := websiteRequest(f.handler, "GET", startDownload(t, f, cookie, csrf).URL, nil, cookie, ""); w.Code != 200 {
		t.Fatalf("after a failed one: %d %s", w.Code, w.Body.String())
	}
}
