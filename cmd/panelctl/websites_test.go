//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/api"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/sitebackups"
	"sifruno/internal/wizard"
)

const (
	testJobID    = "0123456789abcdef0123456789abcdef"
	testSecret   = "correct-horse-battery-staple"
	testSiteID   = "fedcba9876543210fedcba9876543210"
	testSiteBase = "/api/v1/websites/sites/" + testSiteID
)

var testBackupID = strings.Repeat("a", 64)

// panelStub answers the routes a websites command calls, with the API's own
// types, behind the access key of a real state folder.
type panelStub struct {
	t      *testing.T
	state  string
	server *httptest.Server
	mu     sync.Mutex
	calls  []string
	bodies map[string]map[string]any
	// answers are each route's answers in order; the last one repeats.
	answers map[string][]stubAnswer
}

type stubAnswer struct {
	status int
	body   any
	drop   bool // close the connection, as a restarting panel does
	cut    bool // stop half way through the body, as a panel killed then does
	hang   bool // never answer
}

func newPanelStub(t *testing.T) *panelStub {
	t.Helper()
	state := filepath.Join(t.TempDir(), "state")
	if _, err := operator.Open(filepath.Join(state, "operator")); err != nil {
		t.Fatal(err)
	}
	p := &panelStub{t: t, state: state, bodies: map[string]map[string]any{}, answers: map[string][]stubAnswer{}}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := r.Method + " " + r.URL.Path
		p.mu.Lock()
		p.calls = append(p.calls, route)
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			body := map[string]any{}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Error(err)
			}
			p.bodies[route] = body
		}
		var answer stubAnswer
		queued := p.answers[route]
		if len(queued) > 0 {
			answer = queued[0]
			if len(queued) > 1 {
				p.answers[route] = queued[1:]
			}
		}
		p.mu.Unlock()
		switch {
		case answer.drop:
			panic(http.ErrAbortHandler)
		case answer.hang:
			<-r.Context().Done()
		case answer.cut:
			w.Header().Set("Content-Length", "400")
			_, _ = w.Write([]byte(`{"job":{`))
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		case answer.status != 0:
			w.WriteHeader(answer.status)
			_ = json.NewEncoder(w).Encode(answer.body)
		case route == "POST /api/v1/session/login":
			_ = json.NewEncoder(w).Encode(map[string]any{"authenticated": true, "csrf_token": "csrf"})
		case route == "POST /api/v1/session/logout":
			_, _ = w.Write([]byte("{}"))
		default:
			t.Error("unexpected request", route)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(p.server.Close)
	quickly(t)
	return p
}

// quickly makes waits short and Ctrl+C never pressed.
func quickly(t *testing.T) {
	poll, back, limit, blimit, ctx, in := websitePoll, backupPoll, websiteWaitLimit, backupWaitLimit, waitContext, passwordInput
	websitePoll, backupPoll = time.Millisecond, time.Millisecond
	websiteWaitLimit, backupWaitLimit = 5*time.Second, 5*time.Second
	waitContext = func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) }
	t.Cleanup(func() {
		websitePoll, backupPoll, websiteWaitLimit, backupWaitLimit, waitContext, passwordInput = poll, back, limit, blimit, ctx, in
	})
}

func (p *panelStub) on(route string, answers ...stubAnswer) { p.answers[route] = answers }

func (p *panelStub) called(route string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, c := range p.calls {
		if c == route {
			n++
		}
	}
	return n
}

func (p *panelStub) run(args ...string) (string, string, error) {
	var out, errs bytes.Buffer
	err := run(append([]string{"--state", p.state, "--panel-url", p.server.URL, "websites"}, args...), &out, &errs)
	return out.String(), errs.String(), err
}

func ok(body any) stubAnswer { return stubAnswer{status: 200, body: body} }

func problem(status int, detail string, errs ...map[string]string) stubAnswer {
	return stubAnswer{status: status, body: map[string]any{"title": http.StatusText(status), "status": status, "detail": detail, "errors": errs}}
}

func jobBody(state string, stepStates ...string) stubAnswer {
	job := wizard.Job{ID: testJobID, Kind: wizard.KindPHP, Domain: "shop.example.com", State: state}
	for i, s := range stepStates {
		job.Steps = append(job.Steps, wizard.Step{Name: []string{"account", "web"}[i], Title: []string{"Create the hosting account", "Put the site live with PHP"}[i], State: s})
	}
	switch state {
	case wizard.StateSucceeded:
		job.Result = &wizard.Result{URL: "http://shop.example.com", AccountID: testSiteID}
	case wizard.StateFailed:
		job.Error = &wizard.Failure{Step: "web", What: "The site was not put live.", Why: "The web server refused it.", Next: "Check the web server, then create it again.", Technical: "openlitespeed -t failed"}
	}
	return ok(map[string]any{"job": job})
}

func listBody() stubAnswer { return listIn("active") }

func listIn(state string) stubAnswer {
	sites := []api.Website{{AccountID: testSiteID, Domain: "shop.example.com", Kind: "php", State: state, Revision: 7, PHPVersion: "8.3", HTTPS: api.WebsiteHTTPS{Temporary: true}, Aliases: []api.WebsiteDomain{{Name: "www.shop.example.com"}}}}
	return ok(map[string]any{"sites": sites})
}

func passwordFile(t *testing.T, text string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWebsitesList(t *testing.T) {
	p := newPanelStub(t)
	p.on("GET /api/v1/websites/sites", listBody())
	out, _, err := p.run("list")
	if err != nil || !strings.Contains(out, "shop.example.com") || !strings.Contains(out, "temporary") {
		t.Fatal(out, err)
	}
	out, _, err = p.run("list", "--json")
	var read struct{ Sites []api.Website }
	if err != nil || json.Unmarshal([]byte(out), &read) != nil || len(read.Sites) != 1 {
		t.Fatal(out, err)
	}
	if p.called("POST /api/v1/session/logout") != 2 {
		t.Fatal("sessions were left open", p.calls)
	}
}

func TestWebsitesRefusedBeforeAnyRequest(t *testing.T) {
	p := newPanelStub(t)
	passwordInput = nil
	secretFile := passwordFile(t, testSecret+"\n", 0o600)
	wp := []string{"create", "--domain", "a.example", "--type", "wordpress", "--php", "8.3", "--title", "T", "--admin-user", "u", "--admin-email", "u@a.example"}
	php := []string{"create", "--domain", "a.example", "--type", "php", "--php", "8.3"}
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"password as option":        {append(wp, "--password", testSecret), "never an option"},
		"password as option=":       {append(wp, "--admin-password="+testSecret), "never an option"},
		"database password":         {append(php, "-database-password", testSecret), "never an option"},
		"stray word":                {append(php, testSecret), "does not take"},
		"unknown option":            {append(php, "--secret="+testSecret), "does not take"},
		"password as file path":     {append(wp, "--password-file", testSecret), "could not be read"},
		"no password":               {wp, "requires"},
		"no type":                   {[]string{"create", "--domain", "a.example", "--php", "8.3"}, "--type"},
		"PHP with a title":          {append(php, "--title", "T"), "no WordPress title"},
		"plan and disk":             {append(php, "--plan", "Small", "--disk", "2048"), "not both"},
		"small disk":                {append(php, "--disk", "5"), "1024"},
		"bad job":                   {[]string{"job", "--id", "../x"}, "job requires"},
		"no domain":                 {[]string{"backup"}, "--domain"},
		"unknown subcommand":        {[]string{"rename", "--domain", "a.example"}, "usage"},
		"delete unconfirmed":        {[]string{"delete", "--domain", "a.example"}, "cannot be undone"},
		"delete another":            {[]string{"delete", "--domain", "a.example", "--confirm", "b.example"}, "Nothing was done"},
		"restore unconfirmed":       {[]string{"restore", "--domain", "a.example", "--backup", testBackupID, "--what", "files"}, "--confirm"},
		"restore of what":           {[]string{"restore", "--domain", "a.example", "--backup", testBackupID, "--confirm", "a.example"}, "--what files"},
		"restore of a short ID":     {[]string{"restore", "--domain", "a.example", "--backup", "aaaa", "--what", "files", "--confirm", "a.example"}, "--backup"},
		"resume with a reason":      {[]string{"resume", "--domain", "a.example", "--reason", "x"}, "does not take"},
		"suspend nothing":           {[]string{"suspend"}, "--domain"},
		"empty password":            {append(wp, "--password-file", passwordFile(t, "\n", 0o600)), "one line"},
		"two lines":                 {append(wp, "--password-file", passwordFile(t, testSecret+"\nmore\n", 0o600)), "one line"},
		"both password and db file": {append(wp, "--password-file", secretFile, "--database-password-file", secretFile), "requires"},
	} {
		out, errs, err := p.run(tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Error(name, err)
		} else if strings.Contains(out+errs+err.Error(), testSecret) {
			t.Error(name, "repeated the password")
		}
	}
	if runtime.GOOS != "windows" {
		_, _, err := p.run(append(wp, "--password-file", passwordFile(t, testSecret, 0o640))...)
		if err == nil || !strings.Contains(err.Error(), "chmod 600") || strings.Contains(err.Error(), testSecret) {
			t.Error("a readable file was used:", err)
		}
	}
	if len(p.calls) != 0 {
		t.Fatal("a refused command reached the panel:", p.calls)
	}
	var out, errs bytes.Buffer
	err := run([]string{"--state", p.state, "--panel-url", "http://192.0.2.1:8080", "websites", "list"}, &out, &errs)
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatal("a panel on another machine was accepted:", err)
	}
}

func TestWebsitesCreateSendsThePasswordOnlyToThePanel(t *testing.T) {
	p := newPanelStub(t)
	p.on("POST /api/v1/websites/wordpress", jobBody(wizard.StateRunning, wizard.StepRunning))
	args := []string{"create", "--domain", "shop.example.com", "--type", "wordpress", "--php", "8.3", "--title", "Shop", "--admin-user", "owner", "--admin-email", "owner@shop.example.com", "--plan", "Small", "--json", "--password-file"}
	out, errs, err := p.run(append(args, passwordFile(t, testSecret+"\r\n", 0o400))...)
	if runtime.GOOS == "windows" {
		return // files are refused there
	}
	if err != nil || strings.Contains(out+errs, testSecret) || !strings.Contains(errs, testJobID) || !json.Valid([]byte(out)) {
		t.Fatal(out, errs, err)
	}
	body := p.bodies["POST /api/v1/websites/wordpress"]
	want := map[string]any{"domain": "shop.example.com", "title": "Shop", "admin_user": "owner", "admin_email": "owner@shop.example.com", "admin_password": testSecret, "php_version": "8.3", "plan": "Small"}
	got, _ := json.Marshal(body)
	wanted, _ := json.Marshal(want)
	if string(got) != string(wanted) {
		t.Fatalf("sent %s", got)
	}
}

func TestWebsitesCreateFromStandardInputAndRefusal(t *testing.T) {
	p := newPanelStub(t)
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	_, _ = write.WriteString(testSecret + "\n")
	write.Close()
	passwordInput = read
	// A panel that echoed the password would still not get it printed.
	p.on("POST /api/v1/websites/php", problem(422, "The database password "+testSecret+" must be longer.", map[string]string{"location": "body.database_password", "message": "database_password was refused"}, map[string]string{"message": "step: check"}))
	out, errs, err := p.run("create", "--domain", "shop.example.com", "--type", "php", "--php", "8.3", "--database-password-file", "-", "--disk", "2048")
	if err == nil || !strings.Contains(err.Error(), "must be longer") || !strings.Contains(err.Error(), "Technical details: step: check") || strings.Contains(err.Error(), "was refused") {
		t.Fatal(err)
	}
	if strings.Contains(out+errs+err.Error(), testSecret) {
		t.Fatal("the password was printed")
	}
	body := p.bodies["POST /api/v1/websites/php"]
	if body["database"] != "create" || body["database_password"] != testSecret || body["quota_mib"] != float64(2048) {
		t.Fatal(body)
	}
}

func TestWebsitesWaitPrintsEachStepOnceThroughARestart(t *testing.T) {
	p := newPanelStub(t)
	p.on("POST /api/v1/websites/php", jobBody(wizard.StateRunning, wizard.StepPending, wizard.StepPending))
	p.on("GET /api/v1/websites/jobs/"+testJobID,
		jobBody(wizard.StateRunning, wizard.StepRunning, wizard.StepPending),
		jobBody(wizard.StateRunning, wizard.StepRunning, wizard.StepPending),
		stubAnswer{drop: true}, stubAnswer{drop: true},
		problem(401, "Sign in again."),
		jobBody(wizard.StateSucceeded, wizard.StepDone, wizard.StepDone))
	out, errs, err := p.run("create", "--domain", "shop.example.com", "--type", "php", "--php", "8.3", "--wait")
	if err != nil {
		t.Fatal(out, errs, err)
	}
	for _, line := range []string{"Create the hosting account: running\n", "Create the hosting account: done\n", "Put the site live with PHP: done\n", "The website is ready: http://shop.example.com\n"} {
		if strings.Count(out, line) != 1 {
			t.Fatalf("%q is not there once:\n%s", line, out)
		}
	}
	if strings.Count(errs, "still waiting") != 1 || strings.Count(errs, "answers again") != 1 || p.called("POST /api/v1/session/login") != 2 {
		t.Fatal(errs, p.calls)
	}
}

func TestWebsitesJobThatFailed(t *testing.T) {
	p := newPanelStub(t)
	p.on("GET /api/v1/websites/jobs/"+testJobID, jobBody(wizard.StateFailed, wizard.StepDone, wizard.StepFailed))
	_, _, err := p.run("job", "--id", testJobID, "--wait")
	for _, part := range []string{"The site was not put live.", "Why: The web server refused it.", "What to do next: Check the web server", "openlitespeed -t failed"} {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Fatal(err)
		}
	}
	// Without --wait it exits 1 as well, so a script stops here.
	out, _, err := p.run("job", "--id", testJobID)
	if err == nil || !strings.Contains(err.Error(), "What to do next") || !strings.Contains(out, "shop.example.com: failed") {
		t.Fatal(out, err)
	}
	out, _, err = p.run("job", "--id", testJobID, "--json")
	if err == nil || !json.Valid([]byte(out)) {
		t.Fatal(out, err)
	}
	p.on("GET /api/v1/websites/jobs/"+testJobID, problem(404, "That website job was not found. The panel keeps the newest 50 jobs."))
	if _, _, err = p.run("job", "--id", testJobID, "--wait"); err == nil || !strings.Contains(err.Error(), "newest 50 jobs") {
		t.Fatal(err)
	}
}

func TestWebsitesWaitStops(t *testing.T) {
	p := newPanelStub(t)
	p.on("GET /api/v1/websites/jobs/"+testJobID, jobBody(wizard.StateRunning, wizard.StepRunning))
	websiteWaitLimit = 50 * time.Millisecond
	_, _, err := p.run("job", "--id", testJobID, "--wait")
	if err == nil || !strings.Contains(err.Error(), "Gave up waiting") || !strings.Contains(err.Error(), "panelctl websites job --id "+testJobID) {
		t.Fatal(err)
	}
	websiteWaitLimit = time.Minute
	waitContext = func() (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(30*time.Millisecond, cancel) // as Ctrl+C does
		return ctx, cancel
	}
	_, _, err = p.run("job", "--id", testJobID, "--wait")
	if err == nil || !strings.Contains(err.Error(), "Stopped waiting. The job goes on") {
		t.Fatal(err)
	}
}

func TestWebsitesBackup(t *testing.T) {
	p := newPanelStub(t)
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	running := &sitebackups.BackupJob{Kind: "backup", StartedAt: at}
	backups := func(job *sitebackups.BackupJob, last *sitebackups.BackupResult) stubAnswer {
		return ok(api.SiteBackups{Configured: true, Ready: true, Domain: "shop.example.com", Site: sitebackups.Site{Running: job, LastBackup: last}, Snapshots: []hostaccounts.Snapshot{{ID: strings.Repeat("a", 64), Time: at, Bytes: 12, Files: 3, Databases: []string{}}}})
	}
	done := &sitebackups.BackupResult{Kind: "backup", Status: "succeeded", StartedAt: at, FinishedAt: at, Message: "The site and its databases were backed up."}
	p.on("GET /api/v1/websites/sites", listBody())
	p.on("POST "+testSiteBase+"/backups", stubAnswer{status: 202, body: map[string]any{"running": running}})
	p.on("GET "+testSiteBase+"/backups", backups(running, nil), backups(nil, done))
	out, errs, err := p.run("backup", "--domain", "shop.example.com", "--wait")
	if err != nil || !strings.Contains(out, "were backed up") || p.called("GET "+testSiteBase+"/backups") != 2 {
		t.Fatal(out, errs, err)
	}
	failed := *done
	failed.Status, failed.Message, failed.Step, failed.Detail = "failed", "The storage did not answer.", "snapshot", "ssh: connect refused"
	p.on("GET "+testSiteBase+"/backups", backups(nil, &failed))
	if _, _, err = p.run("backup", "--domain", "shop.example.com", "--wait"); err == nil || !strings.Contains(err.Error(), "did not answer") || !strings.Contains(err.Error(), "connect refused") {
		t.Fatal(err)
	}
	// A restart forgets a running backup: that is not a success.
	p.on("GET "+testSiteBase+"/backups", backups(nil, nil))
	if _, _, err = p.run("backup", "--domain", "shop.example.com", "--wait"); err == nil || !strings.Contains(err.Error(), "no record") {
		t.Fatal(err)
	}
	p.on("GET "+testSiteBase+"/backups", backups(nil, done))
	out, _, err = p.run("backups", "--domain", "shop.example.com")
	if err != nil || !strings.Contains(out, strings.Repeat("a", 64)) || !strings.Contains(out, "Last backup succeeded") {
		t.Fatal(out, err)
	}
	p.on("GET "+testSiteBase+"/backups", ok(api.SiteBackups{Configured: true, Domain: "shop.example.com", SnapshotsError: "The storage server did not answer."}))
	out, _, err = p.run("backups", "--domain", "shop.example.com", "--json")
	if err == nil || !strings.Contains(err.Error(), "did not answer") || !json.Valid([]byte(out)) {
		t.Fatal(out, err)
	}
	p.on("POST "+testSiteBase+"/backups", problem(409, "Backup storage is not set up, so nothing was started. Set it up under Backups first."))
	if _, _, err = p.run("backup", "--domain", "shop.example.com"); err == nil || !strings.Contains(err.Error(), "Set it up under Backups") {
		t.Fatal(err)
	}
}

func TestWebsitesRestore(t *testing.T) {
	p := newPanelStub(t)
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	backups := func(job *sitebackups.BackupJob, last *sitebackups.BackupResult) stubAnswer {
		return ok(api.SiteBackups{Configured: true, Ready: true, Domain: "shop.example.com", Site: sitebackups.Site{Running: job, LastRestore: last}})
	}
	running := &sitebackups.BackupJob{Kind: "restore", StartedAt: at}
	done := &sitebackups.BackupResult{Kind: "restore", Status: "succeeded", StartedAt: at, FinishedAt: at, Message: "The site's files were restored."}
	post, get := "POST "+testSiteBase+"/backups/restore", "GET "+testSiteBase+"/backups"
	args := []string{"restore", "--domain", "shop.example.com", "--backup", testBackupID, "--what", "files", "--confirm", "shop.example.com"}
	p.on("GET /api/v1/websites/sites", listBody())
	p.on(post, stubAnswer{status: 202, body: map[string]any{"running": running}})
	p.on(get, backups(running, nil), backups(nil, done))
	out, errs, err := p.run(append(args, "--wait")...)
	if err != nil || !strings.Contains(out, "Restore of shop.example.com started") || !strings.Contains(out, "were restored") || p.called(get) != 2 {
		t.Fatal(out, errs, err)
	}
	if b := p.bodies[post]; b["snapshot"] != testBackupID || b["what"] != "files" || b["confirm_domain"] != "shop.example.com" || b["expected_revision"] != float64(7) || b["backup_first"] != true {
		t.Fatal(b)
	}
	if _, _, err = p.run(append(args, "--no-backup-first")...); err != nil || p.bodies[post]["backup_first"] != false {
		t.Fatal(err, p.bodies[post])
	}
	failed := *done
	failed.Status, failed.BeforeFailed, failed.Message, failed.Detail = "failed", true, "Nothing was restored, because the backup before it failed.", "ssh: connect refused"
	p.on(get, backups(nil, &failed))
	if _, _, err = p.run(append(args, "--wait")...); err == nil || !strings.Contains(err.Error(), "Nothing was restored") || !strings.Contains(err.Error(), "connect refused") {
		t.Fatal(err)
	}
	// An older restore's result is not this one's.
	older := *done
	older.StartedAt = at.Add(-time.Hour)
	p.on(get, backups(nil, &older))
	if _, _, err = p.run(append(args, "--wait")...); err == nil || !strings.Contains(err.Error(), "no longer says this restore runs") {
		t.Fatal(err)
	}
	p.on(post, stubAnswer{drop: true})
	if _, _, err = p.run(args...); err == nil || !strings.Contains(err.Error(), "may or may not have started") {
		t.Fatal(err)
	}
}

func TestWebsitesSuspendAndResume(t *testing.T) {
	p := newPanelStub(t)
	route := "POST " + testSiteBase + "/state"
	p.on("GET /api/v1/websites/sites", listBody())
	p.on(route, ok(map[string]any{"state": "suspended"}))
	out, _, err := p.run("suspend", "--domain", "shop.example.com")
	b := p.bodies[route]
	if _, sent := b["reason"]; err != nil || sent || b["state"] != "suspended" || b["expected_revision"] != float64(7) || !strings.Contains(out, "resume --domain shop.example.com") {
		t.Fatal(out, err, b)
	}
	// An empty reason is one: it takes the old one away.
	for _, reason := range []string{"Invoice 1042 is unpaid", ""} {
		if _, _, err = p.run("suspend", "--domain", "shop.example.com", "--reason", reason); err != nil || p.bodies[route]["reason"] != reason {
			t.Fatal(err, p.bodies[route])
		}
	}
	p.on(route, ok(map[string]any{"state": "suspended", "suspension_warning": "Its mailboxes are not closed yet."}))
	if _, errs, err := p.run("suspend", "--domain", "shop.example.com"); err != nil || !strings.Contains(errs, "not closed yet") {
		t.Fatal(errs, err)
	}
	calls := p.called(route)
	if out, _, err = p.run("resume", "--domain", "shop.example.com"); err != nil || !strings.Contains(out, "is not suspended") || p.called(route) != calls {
		t.Fatal(out, err)
	}
	p.on("GET /api/v1/websites/sites", listIn("suspended"))
	p.on(route, ok(map[string]any{"state": "active"}))
	if out, _, err = p.run("resume", "--domain", "shop.example.com"); err != nil || !strings.Contains(out, "is active again") || p.bodies[route]["state"] != "active" {
		t.Fatal(out, err)
	}
	p.on(route, problem(409, "The website changed meanwhile. Reload the page."))
	if _, _, err = p.run("resume", "--domain", "shop.example.com"); err == nil || !strings.Contains(err.Error(), "changed meanwhile") {
		t.Fatal(err)
	}
	p.on(route, stubAnswer{drop: true})
	if _, _, err = p.run("resume", "--domain", "shop.example.com"); err == nil || !strings.Contains(err.Error(), "may or may not have changed") {
		t.Fatal(err)
	}
}

func TestWebsitesDelete(t *testing.T) {
	p := newPanelStub(t)
	route := "POST " + testSiteBase + "/delete"
	args := []string{"delete", "--domain", "shop.example.com", "--confirm", "shop.example.com"}
	p.on("GET /api/v1/websites/sites", listBody())
	p.on(route, ok(api.WebsiteDeleted{Domain: "shop.example.com", Removed: []string{"the files", "the database shop_wp"}, Kept: []string{"shop_wp"}, SuspendedFirst: true}))
	out, _, err := p.run(args...)
	if err != nil || !strings.Contains(out, "is deleted. Removed: the files, the database shop_wp.") || !strings.Contains(out, "Left alone") || !strings.Contains(out, "suspended it first") {
		t.Fatal(out, err)
	}
	if b := p.bodies[route]; b["confirm_domain"] != "shop.example.com" || b["expected_revision"] != float64(7) {
		t.Fatal(b)
	}
	p.on(route, stubAnswer{drop: true})
	if _, _, err = p.run(args...); err == nil || !strings.Contains(err.Error(), "may or may not be deleted") || !strings.Contains(err.Error(), "--id "+testSiteID) {
		t.Fatal(err)
	}
	// All of it was gone already: only the answer had been lost.
	p.on(route, ok(api.WebsiteDeleted{Domain: "shop.example.com", Removed: []string{}, Kept: []string{}}))
	if out, _, err = p.run(args...); err != nil || out != "shop.example.com is deleted.\n" {
		t.Fatalf("%q %v", out, err)
	}
	// Another domain of a website is never a way to delete it.
	calls := p.called(route)
	if _, _, err = p.run("delete", "--domain", "www.shop.example.com", "--confirm", "www.shop.example.com"); err == nil || !strings.Contains(err.Error(), "another domain of the website") || p.called(route) != calls {
		t.Fatal(err)
	}
}

// A delete that stopped half way leaves its website on the list, and the
// domain can have a new website before it is finished. The new one is never
// deleted by guess.
func TestWebsitesDeleteWithADomainListedTwice(t *testing.T) {
	const newID = "0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f"
	p := newPanelStub(t)
	p.on("GET /api/v1/websites/sites", ok(map[string]any{"sites": []api.Website{
		{AccountID: newID, Domain: "shop.example.com", Kind: "php", State: "active", Revision: 1},
		{AccountID: testSiteID, Domain: "shop.example.com", Kind: "php", State: "partly_deleted", Revision: 9}}}))
	remove := func(id string) string { return "POST /api/v1/websites/sites/" + id + "/delete" }
	args := []string{"delete", "--domain", "shop.example.com", "--confirm", "shop.example.com"}
	_, _, err := p.run(args...)
	if err == nil || !strings.Contains(err.Error(), "on the list 2 times") || !strings.Contains(err.Error(), "--id "+newID+"  active") || !strings.Contains(err.Error(), "--id "+testSiteID+"  partly_deleted") {
		t.Fatal(err)
	}
	if _, _, err = p.run(append(args, "--id", testJobID)...); err == nil || !strings.Contains(err.Error(), "has that --id") {
		t.Fatal(err)
	}
	if p.called(remove(newID))+p.called(remove(testSiteID)) != 0 {
		t.Fatal("something was deleted:", p.calls)
	}
	p.on(remove(testSiteID), ok(api.WebsiteDeleted{Domain: "shop.example.com", Removed: []string{"the database shop_wp"}, Kept: []string{}}))
	if _, _, err = p.run(append(args, "--id", testSiteID)...); err != nil || p.called(remove(testSiteID)) != 1 || p.called(remove(newID)) != 0 {
		t.Fatal(err, p.calls)
	}
	// Everything else means the website that is there.
	state := "POST /api/v1/websites/sites/" + newID + "/state"
	p.on(state, ok(map[string]any{"state": "suspended"}))
	if _, _, err = p.run("suspend", "--domain", "shop.example.com"); err != nil || p.called(state) != 1 {
		t.Fatal(err, p.calls)
	}
}

func TestWebsitesDomainIsExact(t *testing.T) {
	p := newPanelStub(t)
	p.on("GET /api/v1/websites/sites", listBody())
	for domain, want := range map[string]string{
		"Shop.example.com":     "No website has the domain",
		"example.com":          "No website has the domain",
		"www.shop.example.com": "own domain, shop.example.com",
	} {
		if _, _, err := p.run("backup", "--domain", domain); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(domain, err)
		}
	}
}

func TestWebsitesAnswerCutOff(t *testing.T) {
	p := newPanelStub(t)
	route := "GET /api/v1/websites/jobs/" + testJobID
	p.on(route, stubAnswer{cut: true}, jobBody(wizard.StateSucceeded, wizard.StepDone, wizard.StepDone))
	if _, _, err := p.run("job", "--id", testJobID, "--wait"); err != nil || p.called(route) != 2 {
		t.Fatal("a cut answer ended the wait:", err, p.called(route))
	}
	for name, answer := range map[string]stubAnswer{"cut": {cut: true}, "unreadable": ok("not a job")} {
		p = newPanelStub(t)
		p.on("POST /api/v1/websites/php", answer)
		_, _, err := p.run("create", "--domain", "a.example.com", "--type", "php", "--php", "8.3", "--wait")
		if err == nil || !strings.Contains(err.Error(), "may or may not be being made") {
			t.Fatal(name, err)
		}
	}
}

func TestWebsitesSignInRefused(t *testing.T) {
	p := newPanelStub(t)
	p.on("POST /api/v1/session/login", problem(429, "Login attempt limit reached"))
	_, _, err := p.run("list")
	if err == nil || !strings.Contains(err.Error(), "Wait 3 seconds") || strings.Contains(err.Error(), "access key") {
		t.Fatal(err)
	}
	p.on("POST /api/v1/session/login", problem(401, "Access key rejected"))
	if _, _, err = p.run("list"); err == nil || !strings.Contains(err.Error(), "access key of --state") {
		t.Fatal(err)
	}
}

func TestWebsitesNotSetUpIsNotWaitedOn(t *testing.T) {
	p := newPanelStub(t)
	route := "GET /api/v1/websites/jobs/" + testJobID
	p.on(route, problem(503, "Website creation is not set up on this server"))
	websiteWaitLimit = 500 * time.Millisecond
	_, _, err := p.run("job", "--id", testJobID, "--wait")
	if err == nil || !strings.Contains(err.Error(), "not set up") || p.called(route) != 1 {
		t.Fatal(err, p.called(route))
	}
}

func TestWebsitesMoveJobIsNotReady(t *testing.T) {
	p := newPanelStub(t)
	p.on("GET /api/v1/websites/jobs/"+testJobID, ok(map[string]any{"job": wizard.Job{ID: testJobID, Kind: wizard.KindMigration,
		Domain: "shop.example.com", State: wizard.StateSucceeded, Result: &wizard.Result{URL: "http://shop.example.com/"}}}))
	out, _, err := p.run("job", "--id", testJobID, "--wait")
	if err != nil || strings.Contains(out, "is ready") || !strings.Contains(out, "The move is not finished") {
		t.Fatal(out, err)
	}
}

func TestWebsitesPasswordFileRules(t *testing.T) {
	p := newPanelStub(t)
	args := []string{"create", "--domain", "a.example.com", "--type", "php", "--php", "8.3", "--database-password-file"}
	_, _, err := p.run(append(args, passwordFile(t, "password\n", 0o600))...)
	if err == nil || !strings.Contains(err.Error(), "shorter than 12") || len(p.calls) != 0 {
		t.Fatal(err, p.calls)
	}
	if os.Geteuid() != 0 {
		t.Skip("only root can make another user's file")
	}
	other := passwordFile(t, testSecret+"\n", 0o600)
	if err = os.Chown(other, 65534, 65534); err != nil {
		t.Skip(err)
	}
	_, _, err = p.run(append(args, other)...)
	if err == nil || !strings.Contains(err.Error(), "another user") || len(p.calls) != 0 {
		t.Fatal(err, p.calls)
	}
}

func TestWebsitesStuckSignOutDoesNotHold(t *testing.T) {
	p := newPanelStub(t)
	logoutWait = 50 * time.Millisecond
	t.Cleanup(func() { logoutWait = 5 * time.Second })
	p.on("GET /api/v1/websites/sites", listBody())
	p.on("POST /api/v1/session/logout", stubAnswer{hang: true})
	start := time.Now()
	if _, _, err := p.run("list"); err != nil || time.Since(start) > 10*time.Second {
		t.Fatal(err, time.Since(start))
	}
}

func TestUsageNamesAccountsDelete(t *testing.T) {
	if !strings.Contains(usage, "accounts delete --id ID --revision N --reason TEXT") || strings.Contains(usage, "prints each step once") {
		t.Fatal(usage)
	}
}
