package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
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
	statusErr error // answered by ExportStatus when set
	fileErr   error // answered by ExportFile when set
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
	if b.statusErr != nil {
		return hostaccounts.ExportStatus{}, b.statusErr
	}
	if s, ok := b.status[id]; ok {
		return s, nil
	}
	return hostaccounts.ExportStatus{AccountID: id, State: hostaccounts.ExportNone, Databases: []string{}}, nil
}

func (b *exportBroker) ExportFile(ctx context.Context, id string) (hostaccounts.ExportStatus, io.ReadCloser, error) {
	b.emu.Lock()
	failed := b.fileErr
	b.emu.Unlock()
	if failed != nil {
		return hostaccounts.ExportStatus{}, nil, failed
	}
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
	f, broker, _, _, site := exportFixtureWith(t)
	return f, broker, site
}

// exportFixtureWith is exportFixture with the databases fake and the
// handler's options, for a test that changes them.
func exportFixtureWith(t *testing.T) (siteFixture, *exportBroker, *fakeDatabases, Options, Website) {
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
	o := Options{Operator: f.manager, Accounts: broker, Wizard: runner, Databases: dbs, AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	f.handler = New(o)
	return f, broker, dbs, o, website(account, job, nil)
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
	if got.Problem == nil || got.Problem.Step != "space" || !strings.HasPrefix(got.Problem.Message, "There is not enough free disk space") ||
		!strings.HasPrefix(got.Problem.Next, "Free up disk space on this server") || !strings.HasPrefix(got.Problem.Detail, "The server has less than 2.0 GiB") {
		t.Fatalf("failed: %+v", got.Problem)
	}
	// The same failure, read by the website's customer: who to ask.
	customer, _ := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	if got := waitExport(t, f, site, customer, "failed"); got.Problem == nil || got.Problem.Next != "Try again later. If it keeps failing, ask whoever runs this server to free up disk space." {
		t.Fatalf("customer: %+v", got.Problem)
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

// The export routes are a customer's too (ownWebsite): each refusal says
// what happened in plain words that are true for both readers, and the part
// of the panel that answered, with the admin's step, is under Technical
// details. Nothing refused reaches the account service.
func TestWebsiteExportRefusalsUsePlainWords(t *testing.T) {
	f, broker, dbs, o, site := exportFixtureWith(t)
	cookie, csrf := websiteSignIn(t, f)
	start := func() *httptest.ResponseRecorder {
		return websiteRequest(f.handler, "POST", exportURL(site, ""), map[string]any{"include_key": false}, cookie, csrf)
	}
	check := func(name string, w *httptest.ResponseRecorder, code int, detail, technical string) {
		t.Helper()
		if w.Code != code || problemDetail(t, w) != detail || !strings.Contains(problemTechnical(t, w), technical) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}

	// The website's databases cannot be listed: nothing starts.
	dbs.mu.Lock()
	dbs.fail["list"] = func(string) error {
		return errors.New("dial unix /run/mysqld/mysqld.sock: connect: no such file or directory")
	}
	dbs.mu.Unlock()
	check("no list of databases", start(), 503, exportNoDBAdmin, "database registry: dial unix")
	customer, customerCSRF := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	check("no list of databases, customer", websiteRequest(f.handler, "POST", exportURL(site, ""), map[string]any{"include_key": false}, customer, customerCSRF), 503, exportNoDBList, "database registry: dial unix")
	dbs.mu.Lock()
	delete(dbs.fail, "list")
	dbs.mu.Unlock()

	// A hosting account that waits for a check.
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "recovery_required" })
	check("recovery required", start(), 503, websiteRecovery, "journalctl -u sifruno-broker")
	broker.change(site.AccountID, func(a *hostaccounts.Account) { a.State = "active" })

	// The account service does not answer for the state, or for the file.
	broker.emu.Lock()
	broker.statusErr = hostaccounts.ErrUnavailable
	broker.emu.Unlock()
	check("no state", websiteRequest(f.handler, "GET", exportURL(site, ""), nil, cookie, ""), 503, exportNoAnswer, "account service: ")
	check("no state to start from", start(), 503, exportNoAnswer, "account service: ")
	broker.emu.Lock()
	broker.statusErr, broker.fileErr = nil, hostaccounts.ErrUnavailable
	broker.emu.Unlock()
	check("no file", websiteRequest(f.handler, "GET", exportURL(site, "/download"), nil, cookie, ""), 503, exportUnread, "account service: ")
	broker.emu.Lock()
	broker.fileErr = nil
	broker.emu.Unlock()
	if len(broker.inputs) != 0 {
		t.Fatalf("a refusal reached the account service: %+v", broker.inputs)
	}

	// Without the export operation the routes say so; what the panel runs
	// without is under Technical details.
	o.Accounts = broker.sitesBroker
	f.handler = New(o)
	check("not set up", websiteRequest(f.handler, "GET", exportURL(site, ""), nil, cookie, ""), 503, exportNotSetUp, "account service")
	check("not set up, start", start(), 503, exportNotSetUp, "account service")

	// A failure the background job records: the reason in plain words, the
	// account service's own words under Technical details.
	for _, c := range []struct {
		err     error
		message string
		detail  string
	}{
		{hostaccounts.ErrInvalid, exportRefused, "account service: "},
		{hostaccounts.ErrUnavailable, exportUnfinish, "account service: "},
		{errors.New("context deadline exceeded"), exportUnfinish, "account service: context deadline exceeded"},
		{hostaccounts.ErrRecovery, websiteRecovery, "journalctl -u sifruno-broker"},
		{&hostaccounts.BackupError{Step: "dump", Detail: "mariadb-dump: Got error: 1045"}, exportDatabase, "mariadb-dump: Got error: 1045"},
	} {
		if p := exportProblem(c.err); p.Message != c.message || !strings.Contains(p.Detail, c.detail) {
			t.Errorf("%v: %+v", c.err, p)
		}
	}
}

// The rules TestCustomerProblemSentencesUsePlainWords keeps for the panel's
// fixed sentences, for words made from the account service's answer.
var (
	readerInternal  = regexp.MustCompile(`(?i)account service|\bbroker\b|hostbroker|journalctl|install\.sh|\binstaller\b|(^|\s)--[a-z]|\brestic\b|\bmariadb\b|\bregistry\b`)
	readerAdminStep = regexp.MustCompile(`(?i)check its log|update and restart|restart the|resume the website|resume it|delete the website|raise the website's quota|check the sifruno services|state (directory|folder) can be written|check that [a-z ]+ is running|settings tab|under backups|set it up|run the installer|free up disk space|check the storage server`)
	readerWords     = regexp.MustCompile(`(?i)\bsites?('s)?\b|scheduled jobs?|sftp keys?|\bexports?\b|\brepositor(y|ies)\b|\bsnapshots?\b|\bdrills?\b`)
	readerHost      = regexp.MustCompile(`(?i)whoever runs this server`)
	readerSentence  = regexp.MustCompile(`[.!?]\s+`)
)

// plainForBoth reports words that a website's customer reads as well as an
// admin and that are not plain for both: an internal name, a word the
// glossary replaces, or a step only an admin can take that is not handed to
// whoever runs this server.
func plainForBoth(t *testing.T, name, text string) {
	t.Helper()
	if strings.TrimSpace(text) == "" {
		t.Errorf("%s: empty", name)
		return
	}
	if m := readerInternal.FindString(text); m != "" {
		t.Errorf("%s names %q, which belongs under Technical details: %q", name, m, text)
	}
	if m := readerWords.FindString(text); m != "" {
		t.Errorf("%s says %q where the glossary has another word: %q", name, m, text)
	}
	for _, s := range readerSentence.Split(text, -1) {
		if m := readerAdminStep.FindString(s); m != "" && !readerHost.MatchString(s) {
			t.Errorf("%s tells every reader %q, a step only an admin can take: %q", name, m, text)
		}
	}
}

// A failed cPanel backup file says what happened and why, and what to do
// next for that problem, in plain words for both readers; the account
// service's step and own words are kept for Technical details.
func TestWebsiteExportFailuresFitEachProblem(t *testing.T) {
	said := map[string][]string{
		"database": {
			"The database examplecom_wp does not exist.",
			"The database examplecom_wp has 2 triggers, which run as a named MariaDB user. The export carries tables and their rows only, as backups do, so this database cannot be exported.",
			"ERROR 2002 (HY000): Can't connect to local server through socket '/run/mysqld/mysqld.sock'",
		},
		"dump": {
			"The dump of the database examplecom_wp grew past 20.0 GiB, the most an export takes of one database, so it was stopped.",
			"mariadb-dump: Got error: 1045",
		},
		"space": {
			"The server has less than 2.0 GiB of disk free, which must stay free for the server itself, so the website was not exported. Free up disk space on the server, then try again.",
		},
		"certificate": {"The website's certificate could not be read as the server keeps it, so the export was stopped. Try again without the certificate; the new host can make one."},
		"files": {
			"The website's home folder could not be opened, so nothing was exported.",
			"A file of the website changed while it was read (it shrank, or stopped being a plain file of the site's own), so the export was stopped. Try again when the site is quiet.",
		},
		"size": {"The website's backup file grew past 50.0 GiB, the most a move into Sifruno takes, so it was stopped. Make the website smaller (old backups, caches, logs), then try again."},
		"time": {"The export took longer than two hours, so it was stopped. Make the website smaller, then try again."},
		"site": {"This hosting account has no website yet, so there is nothing to export."},
		"":     {"hostbroker: export: exit status 1; see journalctl -u sifruno-broker"},
		"tar":  {"tar: ./public_html: Cannot open: Permission denied"},
	}
	next := map[string]string{}
	for step, details := range said {
		for _, detail := range details {
			name := step + " " + detail
			p := exportProblem(&hostaccounts.BackupError{Step: step, Detail: detail})
			plainForBoth(t, name+" message", p.Message)
			plainForBoth(t, name+" next", p.Next)
			if p.Step != step || p.Detail != detail {
				t.Errorf("%s: the account service's words are not kept for Technical details: %+v", name, p)
			}
			if strings.Contains(p.Message+p.Next, detail) {
				t.Errorf("%s: the account service's own sentence is shown to every reader: %+v", name, p)
			}
			if readerHost.MatchString(readerSentence.Split(p.Message, -1)[0]) {
				t.Errorf("%s hands over to the host in its first sentence: %q", name, p.Message)
			}
			next[step] = p.Next
		}
	}
	for _, err := range []error{hostaccounts.ErrConflict, hostaccounts.ErrNotFound, hostaccounts.ErrInvalid, hostaccounts.ErrRecovery, hostaccounts.ErrUnavailable, errors.New("context deadline exceeded")} {
		p := exportProblem(err)
		plainForBoth(t, err.Error()+" message", p.Message)
		plainForBoth(t, err.Error()+" next", p.Next)
		next[err.Error()] = p.Next
	}
	// The next step fits the problem: the one place to act is named.
	for key, want := range map[string]string{
		"space":                          "free up disk space",
		"certificate":                    "without the certificate",
		"size":                           "Make the website smaller",
		"time":                           "Make the website smaller",
		"site":                           "Go back to Websites",
		hostaccounts.ErrConflict.Error(): "Wait a few minutes",
		hostaccounts.ErrRecovery.Error(): "ask whoever runs this server to check the hosting account",
		hostaccounts.ErrNotFound.Error(): "Go back to Websites",
	} {
		if !strings.Contains(strings.ToLower(next[key]), strings.ToLower(want)) {
			t.Errorf("%s: next step %q does not say %q", key, next[key], want)
		}
	}
	// The job's start error says the reason and the next step together.
	p := exportProblem(hostaccounts.ErrConflict)
	var m *huma.ErrorModel
	if !errors.As(exportStartError(hostaccounts.ErrConflict), &m) || m.Detail != p.Message+" "+p.Next {
		t.Errorf("start error: %+v", m)
	}
}
