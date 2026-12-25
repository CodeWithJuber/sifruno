package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/cpsource"
)

// fakeExport keeps each account's file in memory.
type fakeExport struct {
	mu        sync.Mutex
	store     *store
	files     map[string][]byte
	folders   map[string]bool
	jobs      []exportJob
	leftovers []backupLeftover // listed while Dumps ran
	users     []cpsource.DatabaseUser
	failDumps error
	failFiles error
	gate      chan struct{}
	started   chan struct{}
	failOpen  bool
}

func newFakeExport(s *store) *fakeExport {
	return &fakeExport{store: s, files: map[string][]byte{}, folders: map[string]bool{}}
}

func (f *fakeExport) Dumps(_ context.Context, job exportJob, _ backupLeftover, p *exportProgress) ([]cpsource.DatabaseUser, error) {
	listed, _ := f.store.leftovers()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.folders[job.Record.Account.ID] = true
	f.leftovers = append(f.leftovers, listed...)
	p.add(10)
	if f.failDumps != nil {
		return nil, f.failDumps
	}
	return f.users, nil
}

func (f *fakeExport) Archive(_ context.Context, job exportJob, users []cpsource.DatabaseUser, p *exportProgress) (int64, bool, error) {
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.folders[job.Record.Account.ID] = true
	f.jobs = append(f.jobs, job)
	if f.failFiles != nil {
		return 0, false, f.failFiles
	}
	body := []byte("cpmove of " + job.Record.Account.Username + " with " + strings.Join(job.Databases, ",") + " and " + string(rune('0'+len(users))) + " users")
	f.files[job.Record.Account.ID] = body
	p.add(int64(len(body)))
	return int64(len(body)), job.IncludeKey && job.Record.TLS.Fingerprint != "", nil
}

func (f *fakeExport) Open(id, name string) (io.ReadCloser, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.files[id]
	if !ok || f.failOpen || !strings.HasPrefix(name, "cpmove-") {
		return nil, 0, ErrUnavailable
	}
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), nil
}

func (f *fakeExport) Remove(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, id)
	delete(f.folders, id)
	return nil
}

func (f *fakeExport) Folders() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for id := range f.folders {
		out = append(out, id)
	}
	return out, nil
}

func exportStore(t *testing.T) (*store, *fakeExport, *time.Time) {
	t.Helper()
	s, _ := webStore(t)
	s.backup = &fakeBackup{store: s}
	f := newFakeExport(s)
	s.exports.engine = f
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s.exports.now = func() time.Time { return now }
	return s, f, &now
}

func TestExportWritesTheSiteAndServesItOnce(t *testing.T) {
	s, f, _ := exportStore(t)
	ctx := context.Background()
	a := liveSite(t, s, createFixture(t, s))
	f.users = []cpsource.DatabaseUser{{Name: "fixtureacct_wp"}}
	before := recordFor(t, s, a.ID)
	if got, err := s.exportStatus(ctx, a.ID); err != nil || got.State != ExportNone {
		t.Fatalf("status before: %+v %v", got, err)
	}
	got, err := s.exportAccount(ctx, a.ID, ExportInput{Databases: []string{"fixtureacct_wp"}, IncludeKey: true, Reason: "Download as a cPanel backup"}, "test operator")
	if err != nil || got.State != ExportReady || got.Name != "cpmove-fixtureacct.tar.gz" || got.Bytes == 0 || !slices.Equal(got.Databases, []string{"fixtureacct_wp"}) || got.Certificate {
		t.Fatalf("export: %+v %v", got, err)
	}
	if !got.ExpiresAt.Equal(got.StartedAt.Add(exportLifetime)) {
		t.Fatalf("lifetime: %v %v", got.StartedAt, got.ExpiresAt)
	}
	// The temporary dump users were listed while the dumps ran, and are
	// gone from the list after.
	if len(f.leftovers) != 1 || len(f.leftovers[0].Users) != 1 || !restoreUserPattern.MatchString(f.leftovers[0].Users["fixtureacct_wp"]) {
		t.Fatalf("leftovers while dumping: %+v", f.leftovers)
	}
	if left, _ := s.leftovers(); len(left) != 0 {
		t.Fatalf("leftovers after: %+v", left)
	}
	job := f.jobs[0]
	if job.Record.Account.ID != a.ID || !job.IncludeKey || job.Record.Web.PHPVersion != "8.3" || len(job.Aliases) != 0 {
		t.Fatalf("job: %+v", job)
	}
	// An export changes no account and journals nothing.
	if after := recordFor(t, s, a.ID); after.HistorySequence != before.HistorySequence || after.Account.Revision != before.Account.Revision {
		t.Fatalf("the export changed the account: %+v", after.Account)
	}
	status, file, err := s.exportFile(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(file)
	file.Close()
	if int64(len(body)) != status.Bytes || !strings.Contains(string(body), "fixtureacct_wp") {
		t.Fatalf("file: %q %+v", body, status)
	}
	if gone, err := s.deleteExport(ctx, a.ID, ExportDeleteInput{Reason: "Downloaded"}, "test operator"); err != nil || gone.State != ExportNone {
		t.Fatalf("delete: %+v %v", gone, err)
	}
	if _, _, err := s.exportFile(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("file after delete: %v", err)
	}
	if folders, _ := f.Folders(); len(folders) != 0 {
		t.Fatalf("folders after delete: %v", folders)
	}
}

func TestExportRefusesWhatIsNotTheSites(t *testing.T) {
	s, _, _ := exportStore(t)
	ctx := context.Background()
	a := createFixture(t, s)
	in := ExportInput{Reason: "Download as a cPanel backup"}
	var failed *BackupError
	if _, err := s.exportAccount(ctx, a.ID, in, "test operator"); !errors.As(err, &failed) || failed.Step != "site" || !strings.Contains(failed.Detail, "no website") {
		t.Fatalf("an account with no website: %v", err)
	}
	a = liveSite(t, s, a)
	for _, dbs := range [][]string{{"otheracct_wp"}, {"fixtureacct_"}, {"fixtureacct_a", "fixtureacct_a"}, {"fixtureacct_a-b"}} {
		if _, err := s.exportAccount(ctx, a.ID, ExportInput{Databases: dbs, Reason: "x"}, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: %v", dbs, err)
		}
	}
	for _, bad := range []ExportInput{{Reason: ""}, {Reason: " padded "}, {Databases: make([]string, maxBackupDatabases+1), Reason: "x"}} {
		if _, err := s.exportAccount(ctx, a.ID, bad, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if _, err := s.exportAccount(ctx, strings.Repeat("f", 32), in, "test operator"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
	if _, err := s.exportStatus(ctx, strings.Repeat("f", 32)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown account's status: %v", err)
	}
	s.exports.engine = nil
	if _, err := s.exportAccount(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("without the engine: %v", err)
	}
}

func TestExportRunsOneAtATimeAndShowsItsProgress(t *testing.T) {
	s, f, _ := exportStore(t)
	ctx := context.Background()
	a := liveSite(t, s, createFixture(t, s))
	f.gate, f.started = make(chan struct{}), make(chan struct{})
	done := make(chan error)
	go func() {
		_, err := s.exportAccount(ctx, a.ID, ExportInput{Reason: "Download as a cPanel backup"}, "test operator")
		done <- err
	}()
	<-f.started
	got, err := s.exportStatus(ctx, a.ID)
	if err != nil || got.State != ExportRunning || got.Step != ExportStepFiles {
		t.Fatalf("status while running: %+v %v", got, err)
	}
	if _, err := s.exportAccount(ctx, a.ID, ExportInput{Reason: "Again"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second export: %v", err)
	}
	if _, err := s.deleteExport(ctx, a.ID, ExportDeleteInput{Reason: "Stop"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a delete while running: %v", err)
	}
	// The sweep leaves a running export alone.
	if err := s.sweepExports(); err != nil {
		t.Fatal(err)
	}
	close(f.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got, _ := s.exportStatus(ctx, a.ID); got.State != ExportReady {
		t.Fatalf("after: %+v", got)
	}
}

func TestExportFailureLeavesNothing(t *testing.T) {
	s, f, _ := exportStore(t)
	ctx := context.Background()
	a := liveSite(t, s, createFixture(t, s))
	f.failFiles = &BackupError{Step: "space", Detail: "The server has too little disk free."}
	var failed *BackupError
	if _, err := s.exportAccount(ctx, a.ID, ExportInput{Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "space" {
		t.Fatalf("failed export: %v", err)
	}
	f.failFiles = nil
	f.failDumps = &BackupError{Step: "database", Detail: "The database fixtureacct_wp does not exist."}
	if _, err := s.exportAccount(ctx, a.ID, ExportInput{Databases: []string{"fixtureacct_wp"}, Reason: "x"}, "test operator"); !errors.As(err, &failed) || failed.Step != "database" {
		t.Fatalf("failed dump: %v", err)
	}
	items, err := s.exportRecords()
	if err != nil || len(items) != 0 {
		t.Fatalf("records: %+v %v", items, err)
	}
	if folders, _ := f.Folders(); len(folders) != 0 {
		t.Fatalf("folders: %v", folders)
	}
	if left, _ := s.leftovers(); len(left) != 0 {
		t.Fatalf("leftovers: %+v", left)
	}
}

func TestExportSweepRemovesWhatNoExportKeeps(t *testing.T) {
	s, f, now := exportStore(t)
	ctx := context.Background()
	a := liveSite(t, s, createFixture(t, s))
	if _, err := s.exportAccount(ctx, a.ID, ExportInput{Reason: "x"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	// A running record no export holds (a broker stopped half way) and a
	// folder no record names.
	other := strings.Repeat("e", 32)
	if err := s.putExport(other, exportRecord{Op: strings.Repeat("a", 32), State: ExportRunning, Name: "cpmove-xyz.tar.gz", Databases: []string{}, Actor: "a", Reason: "r", StartedAt: *now}); err != nil {
		t.Fatal(err)
	}
	f.folders[other], f.folders[strings.Repeat("c", 32)] = true, true
	if err := s.sweepExports(); err != nil {
		t.Fatal(err)
	}
	if items, _ := s.exportRecords(); len(items) != 1 || items[a.ID].State != ExportReady {
		t.Fatalf("records after the sweep: %+v", items)
	}
	if folders, _ := f.Folders(); !slices.Equal(folders, []string{a.ID}) {
		t.Fatalf("folders after the sweep: %v", folders)
	}
	// 24 hours later the file is gone.
	*now = now.Add(exportLifetime)
	if got, _ := s.exportStatus(ctx, a.ID); got.State != ExportNone {
		t.Fatalf("expired status: %+v", got)
	}
	if err := s.sweepExports(); err != nil {
		t.Fatal(err)
	}
	if items, _ := s.exportRecords(); len(items) != 0 {
		t.Fatalf("records after expiry: %+v", items)
	}
	if folders, _ := f.Folders(); len(folders) != 0 {
		t.Fatalf("folders after expiry: %v", folders)
	}
}

func TestExportUsersAreTheAccountsOwn(t *testing.T) {
	sql := exportUsersSQL("my_site")
	if !strings.Contains(sql, `LIKE 'my\\_site\\_%'`) || strings.Count(sql, ";\n") != 2 {
		t.Fatalf("query: %s", sql)
	}
	yes := strings.Repeat("\tY", len(exportPrivileges))
	some := "\tY\tY" + strings.Repeat("\tN", len(exportPrivileges)-2)
	none := strings.Repeat("\tN", len(exportPrivileges))
	out := "user\tmy_site_wp\tmysql_native_password\t*0123456789ABCDEF0123456789ABCDEF01234567\n" +
		"user\tmy_site_ro\tmysql_native_password\t*0123456789ABCDEF0123456789ABCDEF0123456\n" +
		"user\tmy_site_x_y\tmysql_native_password\t*0123456789ABCDEF0123456789ABCDEF01234567\n" +
		"user\tmy_site_ed\ted25519\tabc\n" +
		"grant\tmy_site_wp\tmy\\_site\\_wp" + yes + "\n" +
		"grant\tmy_site_wp\tmy\\_site\\_other" + yes + "\n" +
		"grant\tmy_site_ro\tmy\\_site\\_wp" + some + "\n" +
		"grant\tmy_site_ed\tmy\\_site\\_wp" + none + "\n" +
		"grant\tmy_site_x_y\tmy\\_site\\_wp" + yes + "\n"
	users, ok := parseExportUsers([]byte(out), "my_site", []string{"my_site", "my_site_x"}, []string{"my_site_wp"})
	if !ok {
		t.Fatal("refused")
	}
	want := []cpsource.DatabaseUser{
		{Name: "my_site_ed", Grants: []cpsource.Grant{}},
		{Name: "my_site_ro", Grants: []cpsource.Grant{{Database: "my_site_wp", Privileges: []string{"SELECT", "INSERT"}}}},
		{Name: "my_site_wp", Hash: "*0123456789ABCDEF0123456789ABCDEF01234567", Grants: []cpsource.Grant{{Database: "my_site_wp", Privileges: []string{"ALL PRIVILEGES"}}}},
	}
	gotJSON, _ := json.Marshal(users)
	wantJSON, _ := json.Marshal(want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("users:\n%s\nwant\n%s", gotJSON, wantJSON)
	}
	for _, bad := range []string{"user\tonly-two\n", "something\telse\n", "grant\tmy_site_wp\tmy\\_site\\_wp\tY\n"} {
		if _, ok := parseExportUsers([]byte(bad), "my_site", nil, nil); ok {
			t.Errorf("%q: accepted", bad)
		}
	}
	if !strings.HasPrefix(createDumpUserSQL("my_site_wp", "sifruno_rst_0123456789abcdef", "pw"), "CREATE USER 'sifruno_rst_0123456789abcdef'@'localhost' IDENTIFIED BY 'pw' WITH MAX_USER_CONNECTIONS 5;\n") {
		t.Fatal("the dump user needs a connection limit")
	}
	if !strings.Contains(createDumpUserSQL("my_site_wp", "sifruno_rst_0123456789abcdef", "pw"), "GRANT SELECT, LOCK TABLES ON `my\\_site\\_wp`.* TO 'sifruno_rst_0123456789abcdef'@'localhost'") {
		t.Fatal("the dump user may only read its one database")
	}
}

func TestExportRoutes(t *testing.T) {
	s, f, _ := exportStore(t)
	a := liveSite(t, s, createFixture(t, s))
	h := handler(s)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://unix"+path, strings.NewReader(body))
		r.Host = "unix"
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	base := "/v1/accounts/" + a.ID + "/export"
	if w := call("GET", base, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"none"`) {
		t.Fatalf("status: %d %s", w.Code, w.Body)
	}
	if w := call("POST", base, `{"input":{"databases":[],"include_key":false,"reason":"Download"},"actor":"admin"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"ready"`) {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
	if w := call("POST", base, `{"input":{"databases":[],"reason":"Download","key":true},"actor":"admin"}`); w.Code != 400 {
		t.Fatalf("an unknown key: %d %s", w.Code, w.Body)
	}
	w := call("GET", base+"/file", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/gzip" || w.Header().Get("Content-Length") == "" || !strings.HasPrefix(w.Body.String(), "cpmove of fixtureacct") {
		t.Fatalf("file: %d %v %s", w.Code, w.Header(), w.Body)
	}
	// ".../export/delete" is the export's, not the account's delete.
	if w := call("POST", base+"/delete", `{"input":{"reason":"Downloaded"},"actor":"admin"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"none"`) {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if got := recordFor(t, s, a.ID); got.Account.State != "active" {
		t.Fatalf("the account: %+v", got.Account)
	}
	if w := call("GET", base+"/file", ""); w.Code != 404 {
		t.Fatalf("file after delete: %d", w.Code)
	}
	f.failFiles = &BackupError{Step: "space", Detail: "The server has too little disk free."}
	if w := call("POST", base, `{"input":{"databases":[],"include_key":false,"reason":"Download"},"actor":"admin"}`); w.Code != 422 || !strings.Contains(w.Body.String(), `"step":"space"`) {
		t.Fatalf("a failed export: %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{base + "/other", base + "/file/x", "/v1/accounts/" + a.ID + "/exports"} {
		if w := call("GET", bad, ""); w.Code != 404 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := call(http.MethodPut, base, ""); w.Code != 404 {
		t.Fatalf("PUT: %d", w.Code)
	}
}

func TestExportStatusAnswersAreChecked(t *testing.T) {
	id := strings.Repeat("a", 32)
	good := ExportStatus{AccountID: id, State: ExportReady, Name: "cpmove-site.tar.gz", Bytes: 10, Databases: []string{}, ExpiresAt: time.Now()}
	if !validExportStatus(id, good) {
		t.Fatal("refused a ready file")
	}
	for _, bad := range []ExportStatus{
		{AccountID: strings.Repeat("b", 32), State: ExportNone},
		{AccountID: id, State: "other"},
		{AccountID: id, State: ExportRunning, Step: "other"},
		{AccountID: id, State: ExportReady, Name: "../x.tar.gz", ExpiresAt: time.Now()},
		{AccountID: id, State: ExportReady, Name: "cpmove-../x.tar.gz", ExpiresAt: time.Now()},
		{AccountID: id, State: ExportReady, Name: "cpmove-x.tar.gz"},
		{AccountID: id, State: ExportNone, Bytes: -1},
	} {
		if validExportStatus(id, bad) {
			t.Errorf("%+v: accepted", bad)
		}
	}
}
