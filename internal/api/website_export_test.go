package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/dbhost"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/wizard"
)

// exportBroker is the sites broker with the export routes, its file in
// memory.
type exportBroker struct {
	*sitesBroker
	emu       sync.Mutex
	inputs    []hostaccounts.ExportInput
	status    map[string]hostaccounts.ExportStatus
	file      []byte
	deleted   []string
	exportErr error
}

func (b *exportBroker) ExportAccount(_ context.Context, id string, in hostaccounts.ExportInput, _ string) (hostaccounts.ExportStatus, error) {
	b.emu.Lock()
	defer b.emu.Unlock()
	b.inputs = append(b.inputs, in)
	if b.exportErr != nil {
		return hostaccounts.ExportStatus{}, b.exportErr
	}
	b.file = []byte("cpmove bytes for " + id)
	s := hostaccounts.ExportStatus{AccountID: id, State: hostaccounts.ExportReady, Name: "cpmove-examplecom.tar.gz", Bytes: int64(len(b.file)), Databases: in.Databases, Certificate: in.IncludeKey, ExpiresAt: time.Now().Add(24 * time.Hour)}
	b.status[id] = s
	return s, nil
}

func (b *exportBroker) ExportStatus(_ context.Context, id string) (hostaccounts.ExportStatus, error) {
	b.emu.Lock()
	defer b.emu.Unlock()
	if s, ok := b.status[id]; ok {
		return s, nil
	}
	return hostaccounts.ExportStatus{AccountID: id, State: hostaccounts.ExportNone, Databases: []string{}}, nil
}

func (b *exportBroker) ExportFile(ctx context.Context, id string) (hostaccounts.ExportStatus, io.ReadCloser, error) {
	s, _ := b.ExportStatus(ctx, id)
	if s.State != hostaccounts.ExportReady {
		return hostaccounts.ExportStatus{}, nil, hostaccounts.ErrNotFound
	}
	b.emu.Lock()
	defer b.emu.Unlock()
	return s, io.NopCloser(strings.NewReader(string(b.file))), nil
}

func (b *exportBroker) DeleteExport(_ context.Context, id string, in hostaccounts.ExportDeleteInput, _ string) (hostaccounts.ExportStatus, error) {
	b.emu.Lock()
	defer b.emu.Unlock()
	delete(b.status, id)
	b.deleted = append(b.deleted, id+": "+in.Reason)
	return hostaccounts.ExportStatus{AccountID: id, State: hostaccounts.ExportNone}, nil
}

func (b *exportBroker) deletedOnes() []string {
	b.emu.Lock()
	defer b.emu.Unlock()
	return append([]string{}, b.deleted...)
}

func exportFixture(t *testing.T) (siteFixture, *exportBroker, Website) {
	t.Helper()
	f := websiteFixture(t)
	store, err := wizard.OpenStore(filepath.Join(realTempDir(t), "wizard"))
	if err != nil {
		t.Fatal(err)
	}
	broker := &exportBroker{sitesBroker: &sitesBroker{}, status: map[string]hostaccounts.ExportStatus{}}
	runner := wizard.New(broker.sitesBroker, wizardDatabaseSpy{}, store, nil)
	t.Cleanup(runner.Wait)
	job := makeSite(t, runner, "example.com", "8.3")
	broker.mu.Lock()
	account := broker.accounts[0]
	broker.mu.Unlock()
	dbs := newFakeDatabases()
	dbs.databases[account.Username+"_wp"] = dbhost.Database{Name: account.Username + "_wp", Owner: account.Username}
	dbs.databases["otheracct_wp"] = dbhost.Database{Name: "otheracct_wp", Owner: "otheracct"}
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, Databases: dbs, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, broker, website(account, job, nil)
}

func exportURL(site Website, rest string) string {
	return "/api/v1/websites/sites/" + site.AccountID + "/backups/export" + rest
}

// waitExport asks for the export until it reaches the state.
func waitExport(t *testing.T, f siteFixture, site Website, cookie *http.Cookie, state string) SiteExport {
	t.Helper()
	for range 200 {
		w := websiteRequest(f.handler, "GET", exportURL(site, ""), nil, cookie, "")
		var got SiteExport
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("export status: %d %s", w.Code, w.Body.String())
		}
		if got.State == state {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the export never reached %s", state)
	return SiteExport{}
}

func TestWebsiteExportMakesTheFileAndHandsItOutOnce(t *testing.T) {
	f, broker, site := exportFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	if got := waitExport(t, f, site, cookie, "none"); got.HasCertificate || len(got.Databases) != 0 {
		t.Fatalf("before: %+v", got)
	}
	w := websiteRequest(f.handler, "POST", exportURL(site, ""), map[string]any{"include_key": true}, cookie, csrf)
	if w.Code != 202 {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	got := waitExport(t, f, site, cookie, "ready")
	if got.Name != "cpmove-examplecom.tar.gz" || !got.Certificate || len(got.Databases) != 1 || got.ExpiresAt.IsZero() {
		t.Fatalf("ready: %+v", got)
	}
	broker.emu.Lock()
	in := broker.inputs[0]
	broker.emu.Unlock()
	if len(in.Databases) != 1 || !strings.HasSuffix(in.Databases[0], "_wp") || in.Databases[0] == "otheracct_wp" || !in.IncludeKey || in.Reason == "" {
		t.Fatalf("the broker was asked for %+v", in)
	}
	w = websiteRequest(f.handler, "GET", exportURL(site, "/download"), nil, cookie, "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/gzip" || !strings.Contains(w.Header().Get("Content-Disposition"), `attachment; filename=cpmove-examplecom.tar.gz`) || w.Body.String() != "cpmove bytes for "+site.AccountID {
		t.Fatalf("download: %d %v %q", w.Code, w.Header(), w.Body.String())
	}
	for range 200 {
		if len(broker.deletedOnes()) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if d := broker.deletedOnes(); len(d) != 1 || !strings.Contains(d[0], "Downloaded") {
		t.Fatalf("the file was not removed after its download: %v", d)
	}
	if w := websiteRequest(f.handler, "GET", exportURL(site, "/download"), nil, cookie, ""); w.Code != 404 || !strings.Contains(w.Body.String(), "24 hours") {
		t.Fatalf("a second download: %d %s", w.Code, w.Body.String())
	}
}

func TestWebsiteExportExplainsAFailure(t *testing.T) {
	f, broker, site := exportFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	broker.exportErr = &hostaccounts.BackupError{Step: "space", Detail: "The server has less than 2.0 GiB of disk free, which must stay free for the server itself, so the website was not exported. Free up disk space on the server, then try again."}
	if w := websiteRequest(f.handler, "POST", exportURL(site, ""), map[string]any{"include_key": false}, cookie, csrf); w.Code != 202 {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	got := waitExport(t, f, site, cookie, "failed")
	if got.Problem == nil || got.Problem.Step != "space" || !strings.HasPrefix(got.Problem.Message, "The server has less than") {
		t.Fatalf("failed: %+v", got.Problem)
	}
	broker.exportErr = &hostaccounts.BackupError{Step: "dump", Detail: "mariadb-dump: Got error: 1045"}
	if w := websiteRequest(f.handler, "POST", exportURL(site, ""), map[string]any{"include_key": false}, cookie, csrf); w.Code != 202 {
		t.Fatalf("start again: %d %s", w.Code, w.Body.String())
	}
	got = waitExport(t, f, site, cookie, "failed")
	if got.Problem == nil || strings.Contains(got.Problem.Message, "1045") || got.Problem.Detail != "mariadb-dump: Got error: 1045" {
		t.Fatalf("MariaDB's words belong under Technical details: %+v", got.Problem)
	}
	// The body takes include_key only, as true or false.
	for _, body := range []any{map[string]any{"include_key": "yes"}, map[string]any{"include_key": true, "databases": []string{"x"}}} {
		if w := websiteRequest(f.handler, "POST", exportURL(site, ""), body, cookie, csrf); w.Code < 400 || w.Code >= 500 {
			t.Errorf("%v: %d", body, w.Code)
		}
	}
}

func TestWebsiteExportIsNotForTokens(t *testing.T) {
	f, broker, site := exportFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "Billing", "expires_in_days": 30}, cookie, csrf)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("token: %d %s", w.Code, w.Body.String())
	}
	body := `{"include_key":true}`
	for _, call := range []*httptest.ResponseRecorder{
		rawRequest(f.handler, "POST", exportURL(site, ""), "application/json", strings.NewReader(body), int64(len(body)), nil, "", created.Token),
		rawRequest(f.handler, "GET", exportURL(site, ""), "", nil, 0, nil, "", created.Token),
		rawRequest(f.handler, "GET", exportURL(site, "/download"), "", nil, 0, nil, "", created.Token),
	} {
		if call.Code != 403 || problemError(t, call) != "token_not_allowed" {
			t.Fatalf("token: %d %s", call.Code, call.Body.String())
		}
	}
	if len(broker.inputs) != 0 {
		t.Fatal("a token's export reached the account service")
	}
}
