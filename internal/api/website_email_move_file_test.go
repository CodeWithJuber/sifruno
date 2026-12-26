package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

// emailFileBroker adds the upload of a backup file to the fake. fileErr is its
// answer when set, given before anything of the file is read.
type emailFileBroker struct {
	*emailCopyBroker
	fileErr  error
	uploaded string
	left     time.Duration
}

func (b *emailFileBroker) OpenMailFile(ctx context.Context, id string, in hostaccounts.MailFileInput, body io.Reader, actor string) (hostaccounts.Migration, error) {
	_ = b.moved(fmt.Sprintf("file %s rev=%d size=%d actor=%s", id, in.ExpectedRevision, in.Size, actor))
	if end, ok := ctx.Deadline(); ok {
		b.left = time.Until(end)
	}
	if b.fileErr != nil {
		return hostaccounts.Migration{}, b.fileErr
	}
	raw, err := io.ReadAll(body)
	b.uploaded = string(raw)
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	return hostaccounts.Migration{ID: testMove, HostKeys: []hostaccounts.MigrationHostKey{}, Via: hostaccounts.ViaMailFile, ExpiresAt: time.Now().Add(time.Hour),
		MailFile: &hostaccounts.MigrationMailFile{User: "shop", Domain: "example.com", Bytes: in.Size, Newest: &at}}, err
}

type fileFixture struct {
	copyFixture
	b *emailFileBroker
}

func mailFileFixture(t *testing.T) fileFixture {
	f := mailCopyFixture(t, openActivity(t, filepath.Join(realTempDir(t), "activity")))
	b := &emailFileBroker{emailCopyBroker: f.b}
	f.handler = New(f.options(b))
	return fileFixture{f, b}
}

// upload sends body as a browser sends a file; unread is what nobody read of it.
func (f fileFixture) upload(body, contentType string, cookie *http.Cookie, csrf string) (w *httptest.ResponseRecorder, unread int) {
	rest := strings.NewReader(body)
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080"+sitePath(f.site, "email/move/file"), rest)
	r.RemoteAddr = "127.0.0.1:14000"
	r.Header.Set("Origin", "http://127.0.0.1:8080")
	r.Header.Set("Content-Type", contentType)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	w = httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w, rest.Len()
}

const fileBytes = "application/octet-stream"

// An admin uploads a backup file for the website, at the revision it has, and
// gets a connection that a copy then takes. Nobody else can.
func TestWebsiteMailFile(t *testing.T) {
	f := mailFileFixture(t)
	f.b.asked = nil
	if w, _ := f.upload("the file", fileBytes, nil, ""); w.Code != 401 {
		t.Fatalf("without a session: %d", w.Code)
	}
	if w, _ := f.upload("the file", fileBytes, f.cookie, ""); w.Code != 403 {
		t.Fatalf("without CSRF: %d", w.Code)
	}
	customer, customerCSRF := customerSession(t, f.siteFixture, f.cookie, f.csrf, "alice", loopback(f.siteFixture), f.site.AccountID)
	if w, _ := f.upload("the file", fileBytes, customer, customerCSRF); w.Code != 403 {
		t.Fatalf("a customer: %d %s", w.Code, w.Body)
	}
	if w, _ := f.upload(`{"file":"x"}`, "application/json", f.cookie, f.csrf); w.Code != 415 {
		t.Fatalf("JSON: %d %s", w.Code, w.Body)
	}
	if len(f.b.asked) != 0 {
		t.Fatalf("the account service was asked: %q", f.b.asked)
	}
	w, _ := f.upload("the file", fileBytes, f.cookie, f.csrf)
	var opened struct {
		Source MigrationSource `json:"source"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &opened) != nil || opened.Source.Via != "mail_file" || opened.Source.ID != testMove || opened.Source.MailFile == nil || opened.Source.MailFile.Newest == nil || f.b.uploaded != "the file" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if want := fmt.Sprintf("file %s rev=%d size=8 actor=local-operator", f.site.AccountID, f.site.Revision); len(f.b.asked) != 1 || f.b.asked[0] != want {
		t.Errorf("%q", f.b.asked)
	}
	// It has the time of an upload, not that of a page's request.
	if f.b.left < time.Hour {
		t.Error(f.b.left)
	}

	// A copy goes over it without a fingerprint, unless it has ended.
	f.b.connection = hostaccounts.Migration{ID: testMove, Via: hostaccounts.ViaMailFile, ExpiresAt: time.Now().Add(time.Hour)}
	f.read(f.post("move/copy", f.body(`["info"]`)))
	<-f.b.copying
	f.read(f.post("move/stop", `{}`))
	f.b.connection.ExpiresAt = time.Now().Add(-time.Minute)
	f.refused(f.post("move/copy", f.body(`["info"]`)), 409, "ended", "The connection to the old server has ended, or what this server had unpacked of the backup file is deleted.", "Connect again.")
	f.b.connection = hostaccounts.Migration{ID: testMove, Via: hostaccounts.ViaArchive, ExpiresAt: time.Now().Add(time.Hour)}
	f.refused(f.post("move/copy", f.body(`["info"]`)), 422, "", "This is no confirmed connection to a cPanel server and no backup file uploaded for this website", "Connect")
}

// Every refusal has its sentence and what to do, after the whole file was read:
// a browser that still sends would show a broken connection instead.
func TestWebsiteMailFileRefused(t *testing.T) {
	f := mailFileFixture(t)
	const kept = "Nothing was changed here, and nothing of the file was kept. Choose the right file, then press Upload."
	for name, c := range map[string]struct {
		err       error
		status    int
		code      string
		why, next string
	}{
		"another account": {&hostaccounts.MigrationError{Step: "mail_file", Detail: "The account shop in the backup file does not have the domain example.com."}, 422, "", "The mailboxes could not be read from this backup file. The account shop in the backup file does not", kept},
		"no room":         {&hostaccounts.MigrationError{Step: "space", Detail: "It needs more than the 2.0 GiB that is free."}, 422, "", "This server does not have room for the mail in the backup file. It needs more than the 2.0 GiB", "Free space on this server, then press Upload again."},
		"a conflict":      {hostaccounts.ErrConflict, 409, "", "The website was changed during the upload, or 16 connections", "press Disconnect where a connection is not needed any more. One whose page is gone ends by itself after 24 hours."},
		"email is off":    {hostaccounts.ErrEmailNotHosted, 409, "", "Email is not on for this website.", "turn email on"},
		"an old service":  {hostaccounts.ErrNotFound, 503, "", "The account service on this server is older than this panel", "Restart it as root"},
		"no answer":       {hostaccounts.ErrUnavailable, 503, "stopped", "The account service on this server did not answer, so the panel cannot tell whether it took the file. One that is older than this panel can look like this too: restart it as root then (systemctl restart sifruno-broker).", "press Upload again. What it unpacked all the same is deleted after 24 hours."},
		"another error":   {errors.New("x"), 503, "stopped", "The account service on this server did not answer", "Upload again."},
	} {
		f.b.fileErr = c.err
		w, unread := f.upload(strings.Repeat("x", 1<<20), fileBytes, f.cookie, f.csrf)
		f.refused(w, c.status, c.code, c.why, c.next)
		if unread != 0 {
			t.Errorf("%s: %d bytes unread", name, unread)
		}
		if strings.Contains(w.Body.String(), "SSH") {
			t.Errorf("%s speaks of a server: %s", name, w.Body)
		}
	}
	// An account service of before, which has no such call.
	f.handler = New(f.options(f.b.emailCopyBroker))
	w, _ := f.upload("the file", fileBytes, f.cookie, f.csrf)
	f.refused(w, 503, "", "The account service on this server is older than this panel", "Restart it as root")
}
