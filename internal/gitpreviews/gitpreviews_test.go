package gitpreviews

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitefiles"
)

var (
	siteID = strings.Repeat("a", 32)
	shopID = strings.Repeat("b", 32)
	source = hostaccounts.GitSource{URL: "https://git.example.com/owner/site", Branch: "main", Into: "public_html"}
)

func commit(n int) string { return fmt.Sprintf("%040x", n) }

func pull(n int, branch string, at int) hostaccounts.GitPull {
	return hostaccounts.GitPull{Number: n, Branch: branch, Commit: commit(at)}
}

// server answers as the account service does. fail, when set, is asked before
// each operation that changes something.
type server struct {
	mu       sync.Mutex
	accounts []hostaccounts.Account
	git      map[string]hostaccounts.GitSource
	open     map[string][]hostaccounts.GitPull
	more     bool
	locked   map[string]string          // password by account
	files    map[string]map[string]bool // files by account
	shows    map[string]string          // the commit a preview has
	packed   string                     // the commit in the website's archive
	calls    []string
	listErr  error
	pullErr  error
	packErr  error
	busy     int // deletes that find running programs
	fail     func(call string) error
	during   func()
	made     int
}

func (s *server) do(call string) error {
	if s.fail != nil {
		if err := s.fail(call); err != nil {
			return err
		}
	}
	s.calls = append(s.calls, call)
	return nil
}

func (s *server) at(id string, revision uint64) (*hostaccounts.Account, error) {
	for i := range s.accounts {
		if s.accounts[i].ID == id {
			if revision != 0 && s.accounts[i].Revision != revision {
				return nil, hostaccounts.ErrConflict
			}
			return &s.accounts[i], nil
		}
	}
	return nil, hostaccounts.ErrNotFound
}

func (s *server) List(context.Context) ([]hostaccounts.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.accounts), s.listErr
}

func (s *server) Create(_ context.Context, in hostaccounts.CreateInput, actor string) (hostaccounts.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.accounts {
		if a.Username == in.Username || a.Domain == in.Domain {
			return hostaccounts.Account{}, hostaccounts.ErrConflict
		}
	}
	if actor != Actor {
		return hostaccounts.Account{}, hostaccounts.ErrInvalid
	}
	if err := s.do("create"); err != nil {
		return hostaccounts.Account{}, err
	}
	s.made++
	a := hostaccounts.Account{ID: fmt.Sprintf("%032x", s.made), Username: in.Username, Domain: in.Domain, Plan: "default", State: "active", Revision: 1, Limits: hostaccounts.DefaultLimits}
	s.accounts = append(s.accounts, a)
	s.files[a.ID] = map[string]bool{}
	return a, nil
}

func (s *server) SetState(_ context.Context, id string, in hostaccounts.StateInput, _ string) (hostaccounts.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.at(id, in.ExpectedRevision)
	if err == nil {
		err = s.do(in.State)
	}
	if err != nil {
		return hostaccounts.Account{}, err
	}
	a.State = in.State
	a.Revision++
	return *a, nil
}

func (s *server) SetPlan(_ context.Context, id string, in hostaccounts.PlanInput, _ string) (hostaccounts.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.at(id, in.ExpectedRevision)
	if err == nil {
		err = s.do("plan")
	}
	if err != nil {
		return hostaccounts.Account{}, err
	}
	a.Plan, a.Limits = in.Plan, in.Limits
	a.Revision++
	out := *a
	out.Web = hostaccounts.WebState{}
	return out, nil
}

func (s *server) SetWeb(_ context.Context, id string, in hostaccounts.WebInput, _ string) (hostaccounts.WebResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.at(id, in.ExpectedRevision)
	if err == nil {
		err = s.do("web")
	}
	if err != nil {
		return hostaccounts.WebResult{}, err
	}
	a.Web = hostaccounts.WebState{PHPVersion: in.PHPVersion, QuotaMiB: in.QuotaMiB}
	a.Revision++
	return hostaccounts.WebResult{Account: *a, Web: a.Web}, nil
}

func (s *server) Delete(_ context.Context, id string, in hostaccounts.DeleteInput, _ string) (hostaccounts.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.at(id, in.ExpectedRevision)
	if err != nil {
		return hostaccounts.Account{}, err
	}
	if s.busy > 0 && a.State == "active" {
		s.busy--
		return hostaccounts.Account{}, hostaccounts.ErrDeleteBusy
	}
	if err := s.do("delete " + a.Domain); err != nil {
		return hostaccounts.Account{}, err
	}
	gone := *a
	s.accounts = slices.DeleteFunc(s.accounts, func(a hostaccounts.Account) bool { return a.ID == id })
	return gone, nil
}

func (s *server) Protection(_ context.Context, id string) (hostaccounts.ProtectionView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.at(id, 0)
	if err != nil {
		return hostaccounts.ProtectionView{}, err
	}
	v := hostaccounts.ProtectionView{AccountID: id, Revision: a.Revision}
	if s.locked[id] != "" {
		v.Folders = []hostaccounts.ProtectedFolder{{Path: "/", Users: []string{User}}}
	}
	return v, nil
}

func (s *server) ChangeProtection(_ context.Context, id string, in hostaccounts.ProtectionInput, _ string) (hostaccounts.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.at(id, in.ExpectedRevision)
	if err == nil && (len(hostaccounts.CheckProtectionInput(in)) != 0 || in.Folder != "/" || in.User != User) {
		err = hostaccounts.ErrInvalid
	}
	if err == nil {
		err = s.do("lock")
	}
	if err != nil {
		return hostaccounts.Account{}, err
	}
	s.locked[id] = in.Password
	a.Revision++
	out := *a
	out.Web = hostaccounts.WebState{}
	return out, nil
}

func (s *server) GitPulls(_ context.Context, id, _ string) (hostaccounts.GitStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.during != nil {
		s.mu.Unlock()
		s.during()
		s.mu.Lock()
	}
	s.calls = append(s.calls, "pulls")
	if s.pullErr != nil {
		return hostaccounts.GitStatus{}, s.pullErr
	}
	from, connected := s.git[id]
	if !connected {
		return hostaccounts.GitStatus{}, &hostaccounts.FileError{Code: sitefiles.ErrGitNotConnected}
	}
	return hostaccounts.GitStatus{Connected: true, Source: from, Pulls: &hostaccounts.GitPulls{Open: slices.Clone(s.open[id]), More: s.more}}, nil
}

func (s *server) PackGit(_ context.Context, id, branch, _ string) (hostaccounts.GitStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.packErr != nil {
		return hostaccounts.GitStatus{}, s.packErr
	}
	for _, p := range s.open[id] {
		if slices.Contains(branches(p), branch) {
			if err := s.do("pack " + branch); err != nil {
				return hostaccounts.GitStatus{}, err
			}
			s.packed = p.Commit
			return hostaccounts.GitStatus{Connected: true, Source: s.git[id], Pack: &hostaccounts.GitPack{Commit: p.Commit, Subject: "A change", Files: 1, Size: 40}}, nil
		}
	}
	return hostaccounts.GitStatus{}, &hostaccounts.FileError{Code: sitefiles.ErrGitNoBranch}
}

func (s *server) ListFiles(_ context.Context, id, path, _ string) (hostaccounts.FileList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := hostaccounts.FileList{Path: path}
	for name := range s.files[id] {
		if rest, ok := strings.CutPrefix(name, path+"/"); ok && !strings.Contains(rest, "/") {
			out.Entries = append(out.Entries, hostaccounts.FileEntry{Name: rest})
		}
	}
	return out, nil
}

func (s *server) DownloadFile(_ context.Context, id, path, _ string) (hostaccounts.FileEntry, io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if path != sitefiles.GitPackFile {
		return hostaccounts.FileEntry{}, nil, errors.New("a preview reads nothing else of its website")
	}
	if err := s.do("download"); err != nil {
		return hostaccounts.FileEntry{}, nil, err
	}
	return hostaccounts.FileEntry{Name: "preview.zip", Size: 40}, io.NopCloser(strings.NewReader(s.packed)), nil
}

func (s *server) UploadFile(_ context.Context, id string, in hostaccounts.FileUploadInput, body io.Reader, _ string) (hostaccounts.FileEntry, error) {
	raw, err := io.ReadAll(body)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || int64(len(raw)) != in.Size {
		return hostaccounts.FileEntry{}, hostaccounts.ErrInvalid
	}
	if err := s.do("upload"); err != nil {
		return hostaccounts.FileEntry{}, err
	}
	s.files[id][in.Path] = true
	return hostaccounts.FileEntry{}, nil
}

func (s *server) DeleteFile(_ context.Context, id, path, _ string) (hostaccounts.FileEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if (id == siteID || id == shopID) && path != sitefiles.GitPackFile {
		return hostaccounts.FileEntry{}, errors.New("a file of the website")
	}
	if err := s.do("remove " + path); err != nil {
		return hostaccounts.FileEntry{}, err
	}
	if !s.files[id][path] && path != sitefiles.GitPackFile {
		return hostaccounts.FileEntry{}, &hostaccounts.FileError{Code: sitefiles.ErrNotFound}
	}
	delete(s.files[id], path)
	return hostaccounts.FileEntry{}, nil
}

func (s *server) MakeFolder(_ context.Context, id, path, _ string) (hostaccounts.FileEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "folder "+path)
	if path == "public_html" {
		return hostaccounts.FileEntry{}, &hostaccounts.FileError{Code: sitefiles.ErrExists}
	}
	return hostaccounts.FileEntry{}, nil
}

func (s *server) ExtractArchive(_ context.Context, id string, in hostaccounts.FileExtractInput, _ string) (hostaccounts.FileExtract, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locked[id] == "" {
		return hostaccounts.FileExtract{}, errors.New("files before the password")
	}
	if !s.files[id][in.Path] {
		return hostaccounts.FileExtract{}, &hostaccounts.FileError{Code: sitefiles.ErrNotFound}
	}
	if err := s.do("extract " + in.To); err != nil {
		return hostaccounts.FileExtract{}, err
	}
	s.files[id][in.To+"/index.html"] = true
	s.shows[id] = s.packed
	return hostaccounts.FileExtract{Files: 1}, nil
}

// previews are the accounts that are neither website.
func (s *server) previews() []hostaccounts.Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.accounts), func(a hostaccounts.Account) bool { return a.ID == siteID || a.ID == shopID })
}

type fixture struct {
	*Runner
	server *server
	now    time.Time
	dir    string
	certs  Certificates
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	web := hostaccounts.WebState{PHPVersion: "8.3", QuotaMiB: 5120}
	limits := hostaccounts.DefaultLimits
	limits.MemoryMiB = 2048
	f := &fixture{now: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC), dir: filepath.Join(dir, "git-previews"), server: &server{
		accounts: []hostaccounts.Account{
			{ID: siteID, Username: "blogowner", Domain: "example.com", State: "active", Revision: 7, Web: web, Limits: limits},
			{ID: shopID, Username: "shopowner", Domain: "shop.example.com", State: "active", Revision: 3, Web: web, Limits: hostaccounts.DefaultLimits},
		},
		git:    map[string]hostaccounts.GitSource{siteID: source, shopID: source},
		open:   map[string][]hostaccounts.GitPull{},
		locked: map[string]string{}, files: map[string]map[string]bool{}, shows: map[string]string{},
	}}
	f.reopen(t)
	return f
}

func (f *fixture) reopen(t *testing.T) {
	t.Helper()
	r, err := Open(Config{Dir: f.dir, Broker: f.server, Certificates: f.certs, Address: "203.0.113.9", Now: func() time.Time { return f.now }})
	if err != nil {
		t.Fatal(err)
	}
	f.Runner = r
}

func (f *fixture) on(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := f.TurnOn(id, "example.com"); err != nil {
			t.Fatal(err)
		}
	}
}

// settle works until nothing is due.
func (f *fixture) settle(t *testing.T) {
	t.Helper()
	for range 200 {
		if !f.step(context.Background()) {
			return
		}
	}
	t.Fatal("the worker never rests")
}

// later lets time pass and then works until nothing is due.
func (f *fixture) later(t *testing.T, d time.Duration) {
	t.Helper()
	f.now = f.now.Add(d)
	f.settle(t)
}

func (f *fixture) branches(id string) (out []string) {
	for _, p := range f.Get(id).Previews {
		word := p.Branch
		if p.Live != p.Commit {
			word += " not ready"
		}
		if p.Removing != "" {
			word += " " + p.Removing
		}
		out = append(out, word)
	}
	return out
}

func (f *fixture) has(t *testing.T, want ...string) {
	t.Helper()
	if got := f.branches(siteID); !slices.Equal(got, want) {
		t.Fatalf("previews %v, want %v", got, want)
	}
	if got := len(f.server.previews()); got != len(want) {
		t.Fatalf("%d accounts for %d previews", got, len(want))
	}
}

func TestAPreviewFromStartToEnd(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.settle(t)
	f.has(t)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "feature/menu", 1)}
	f.server.calls = nil
	f.later(t, Interval)
	f.has(t, "feature/menu")
	want := []string{"pulls", "create", "plan", "web", "lock", "pack feature/menu", "download", "upload", "remove " + sitefiles.GitPackFile, "extract public_html", "remove preview.zip"}
	if !slices.Equal(f.server.calls, want) {
		t.Fatalf("calls\n%q\nwant\n%q", f.server.calls, want)
	}
	v := f.Get(siteID)
	p, a := v.Previews[0], f.server.previews()[0]
	if !strings.HasPrefix(p.Domain, "pr7-") || !strings.HasSuffix(p.Domain, ".203-0-113-9.sslip.io") || a.Domain != p.Domain || a.Username != p.Username || p.AccountID != a.ID {
		t.Fatalf("preview %+v, account %+v", p, a)
	}
	if a.Limits.MemoryMiB != 2048 || a.Web != (hostaccounts.WebState{PHPVersion: "8.3", QuotaMiB: QuotaMiB}) {
		t.Fatalf("the preview's account: %+v", a)
	}
	if v.User != User || len(v.Password) != 20 || f.server.locked[a.ID] != v.Password {
		t.Fatalf("the password: %+v", v)
	}
	if !f.Is(a.ID) || f.Is(siteID) || f.Is("") {
		t.Fatal("which accounts are previews")
	}
	if err := f.TurnOn(a.ID, a.Domain); !errors.Is(err, ErrPreview) {
		t.Fatalf("previews of a preview: %v", err)
	}

	// A push: the files are replaced, what a program left goes, and nothing
	// is made again.
	f.server.files[a.ID]["public_html/uploads"] = true
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "feature/menu", 2)}
	f.later(t, Interval)
	f.has(t, "feature/menu")
	if f.server.shows[a.ID] != commit(2) || f.server.files[a.ID]["public_html/uploads"] || f.server.made != 1 {
		t.Fatalf("after a push: %v %v", f.server.shows, f.server.files[a.ID])
	}
	// Nothing new: nothing but a look.
	f.server.calls = nil
	f.later(t, Interval)
	if !slices.Equal(f.server.calls, []string{"pulls"}) {
		t.Fatalf("calls without a push: %q", f.server.calls)
	}

	// The branch is gone: one look is not enough, two are.
	f.server.open[siteID] = nil
	f.later(t, Interval)
	f.has(t, "feature/menu")
	f.later(t, Interval)
	f.has(t)
}

// A Git host names the new commit of a branch before that of its pull
// request, so for a moment they do not match.
func TestOneMissedLookRemovesNothing(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	for i := range 4 {
		f.server.open[siteID] = nil
		f.later(t, Interval)
		f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 2+i)}
		f.later(t, Interval)
	}
	f.has(t, "a")
	// An answer that is cut short removes nothing either.
	f.server.open[siteID], f.server.more = nil, true
	for range 4 {
		f.later(t, Interval)
	}
	f.has(t, "a")
	// Nor does a Git host that is down, or an account service that is.
	f.server.pullErr = &hostaccounts.FileError{Code: sitefiles.ErrGitUnreachable}
	for range 4 {
		f.later(t, maxInterval)
	}
	if p := f.Get(siteID).Problem; p == nil || p.Code != sitefiles.ErrGitUnreachable {
		t.Fatalf("problem %+v", p)
	}
	f.server.listErr = hostaccounts.ErrUnavailable
	for range 4 {
		f.later(t, maxInterval)
	}
	f.server.listErr = nil
	f.has(t, "a")
}

func TestLimits(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID, shopID)
	for n := 9; n >= 1; n-- {
		f.server.open[siteID] = append(f.server.open[siteID], pull(n, fmt.Sprint("b", n), n))
	}
	f.settle(t)
	f.has(t, "b9", "b8", "b7")
	if w := f.Get(siteID).Waiting; len(w) != 6 || w[0].Number != 6 {
		t.Fatalf("waiting %+v", w)
	}
	// A newer pull request does not push another's preview out.
	f.server.open[siteID] = append([]hostaccounts.GitPull{pull(10, "b10", 10)}, f.server.open[siteID]...)
	f.later(t, Interval)
	f.has(t, "b9", "b8", "b7")
	// One that ends makes place for the newest.
	f.server.open[siteID] = slices.DeleteFunc(f.server.open[siteID], func(p hostaccounts.GitPull) bool { return p.Number == 8 })
	f.later(t, Interval)
	f.later(t, Interval)
	f.has(t, "b10", "b9", "b7")
}

func TestServerLimit(t *testing.T) {
	f := newFixture(t)
	for i := range 4 {
		id := strings.Repeat(fmt.Sprint(i+1), 32)
		f.server.accounts = append(f.server.accounts, hostaccounts.Account{ID: id, Username: fmt.Sprint("site", i), Domain: fmt.Sprintf("site%d.example.com", i), State: "active", Revision: 1, Web: hostaccounts.WebState{PHPVersion: "8.3", QuotaMiB: 1024}})
		f.server.git[id] = source
		for n := range 5 {
			f.server.open[id] = append(f.server.open[id], pull(5-n, fmt.Sprint("b", n), 10*i+n+1))
		}
		f.on(t, id)
	}
	f.settle(t)
	if f.server.made != MaxPerServer {
		t.Fatalf("%d previews on the server", f.server.made)
	}
}

// Whatever operation the panel stops after, it goes on after the next start:
// one account, the newest commit, and the password.
func TestRestartInTheMiddle(t *testing.T) {
	for stopped := 1; ; stopped++ {
		f := newFixture(t)
		f.on(t, siteID)
		f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
		left, after := stopped, stopped%2 == 0
		f.server.fail = func(string) error {
			if left--; left == 0 {
				return hostaccounts.ErrUnavailable
			}
			return nil
		}
		for range 2 { // the look, and the work that is cut off
			f.step(context.Background())
		}
		if after {
			f.server.fail = nil
		}
		f.reopen(t)
		f.server.fail = nil
		f.settle(t)
		f.later(t, maxInterval)
		f.has(t, "a")
		a := f.server.previews()[0]
		if f.server.shows[a.ID] != commit(1) || f.server.locked[a.ID] != f.Get(siteID).Password || f.server.made != 1 {
			t.Fatalf("stopped at operation %d: %+v", stopped, f.server)
		}
		if left > 0 {
			if stopped < 9 {
				t.Fatalf("only %d operations", stopped)
			}
			return
		}
	}
}

// The account was made, but its answer never came.
func TestAnAccountMadeWithoutAnAnswerIsFoundAgain(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.step(context.Background())
	p := f.Get(siteID).Previews[0]
	if _, err := f.server.Create(context.Background(), hostaccounts.CreateInput{Username: p.Username, Domain: p.Domain}, Actor); err != nil {
		t.Fatal(err)
	}
	f.reopen(t)
	f.settle(t)
	f.has(t, "a")
}

func TestPreviewsFollowTheirWebsite(t *testing.T) {
	start := func(t *testing.T) *fixture {
		f := newFixture(t)
		f.on(t, siteID)
		f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1), pull(6, "b", 2)}
		f.settle(t)
		f.has(t, "a", "b")
		return f
	}
	state := func(f *fixture, s string) {
		a, _ := f.server.at(siteID, 0)
		a.State = s
		a.Revision++
		f.Look(siteID)
	}
	t.Run("suspended and resumed", func(t *testing.T) {
		f := start(t)
		state(f, "suspended")
		f.server.open[siteID][0].Commit = commit(9)
		f.server.calls = nil
		f.settle(t)
		f.later(t, maxInterval)
		if !slices.Equal(f.server.calls, []string{"suspended", "suspended"}) {
			t.Fatalf("calls while suspended: %q", f.server.calls)
		}
		state(f, "active")
		f.settle(t)
		f.has(t, "a", "b")
		for _, a := range f.server.previews() {
			if a.State != "active" {
				t.Fatalf("still suspended: %+v", a)
			}
		}
	})
	t.Run("suspended for longer than a preview's age", func(t *testing.T) {
		f := start(t)
		state(f, "suspended")
		f.settle(t)
		f.later(t, MaxAge+day)
		state(f, "active")
		f.settle(t)
		f.has(t, "a", "b")
		f.later(t, MaxAge-Interval)
		f.has(t, "a", "b")
		f.later(t, Interval)
		f.has(t)
	})
	t.Run("suspended before the preview is made", func(t *testing.T) {
		f := newFixture(t)
		f.on(t, siteID)
		f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
		f.step(context.Background())
		state(f, "suspended")
		f.settle(t)
		if len(f.server.previews()) != 0 {
			t.Fatal("a preview of a suspended website")
		}
		state(f, "active")
		f.later(t, Interval)
		f.has(t, "a")
	})
	t.Run("deleted", func(t *testing.T) {
		f := start(t)
		f.server.accounts = slices.DeleteFunc(f.server.accounts, func(a hostaccounts.Account) bool { return a.ID == siteID })
		f.Look(siteID)
		f.settle(t)
		f.has(t)
		if f.Get(siteID).On {
			t.Fatal("still on the list")
		}
	})
	t.Run("disconnected", func(t *testing.T) {
		f := start(t)
		delete(f.server.git, siteID)
		f.later(t, Interval)
		f.has(t)
	})
	t.Run("another repository", func(t *testing.T) {
		f := start(t)
		other := source
		other.URL = "https://git.example.com/owner/other"
		f.server.git[siteID] = other
		f.server.open[siteID] = []hostaccounts.GitPull{pull(1, "a", 1)}
		old := f.Get(siteID).Previews[0].Domain
		f.later(t, Interval)
		f.later(t, Interval)
		f.has(t, "a")
		if f.Get(siteID).Previews[0].Domain == old {
			t.Fatal("the preview of another repository was kept")
		}
	})
	t.Run("turned off", func(t *testing.T) {
		f := start(t)
		if err := f.TurnOff(siteID); err != nil {
			t.Fatal(err)
		}
		if f.Get(siteID).On {
			t.Fatal("still on")
		}
		f.reopen(t) // also when the panel stops right then
		f.settle(t)
		f.has(t)
		if len(f.sites) != 0 {
			t.Fatal("still on the list")
		}
	})
}

// One worker does everything, so two looks never run at once. What somebody
// does while a look is on its way is not lost in it.
func TestChangesDuringALook(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.server.during = func() {
		f.server.during = nil
		if err := f.TurnOff(siteID); err != nil {
			t.Error(err)
		}
	}
	f.settle(t)
	if f.server.made != 0 || len(f.sites) != 0 {
		t.Fatalf("turned off during a look, and %d made", f.server.made)
	}

	f.on(t, siteID)
	f.server.calls = nil
	f.server.during = func() {
		f.server.during = nil
		f.Look(siteID)
	}
	f.step(context.Background())
	f.step(context.Background())
	if !slices.Equal(f.server.calls, []string{"pulls", "pulls"}) {
		t.Fatalf("calls %q", f.server.calls)
	}

	// The same from many sides at once, for the race detector.
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			for range 50 {
				f.Look(siteID)
				f.Get(siteID)
				f.Is(shopID)
				_ = f.TurnOn(siteID, "example.com")
			}
		})
	}
	all.Go(func() {
		for range 20 {
			f.step(context.Background())
		}
	})
	all.Wait()
	f.settle(t)
	f.has(t, "a")
}

func TestAgeAndHandEndAPreviewUntilTheNextCommit(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *fixture){
		"age": func(t *testing.T, f *fixture) { f.later(t, MaxAge) },
		"by hand": func(t *testing.T, f *fixture) {
			a := f.server.previews()[0]
			if _, err := f.server.Delete(context.Background(), a.ID, hostaccounts.DeleteInput{ExpectedRevision: a.Revision}, "an admin"); err != nil {
				t.Fatal(err)
			}
			f.later(t, Interval)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.on(t, siteID)
			f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
			f.settle(t)
			end(t, f)
			f.has(t)
			f.reopen(t)
			for range 3 {
				f.later(t, Interval)
			}
			f.has(t)
			f.server.open[siteID][0].Commit = commit(2)
			f.later(t, Interval)
			f.has(t, "a")
		})
	}
}

// beside is a pull request whose commit other branches have too.
func beside(n int, branch string, at int, also ...string) hostaccounts.GitPull {
	p := pull(n, branch, at)
	p.Also = also
	return p
}

// An answer that is cut short has the newest pull requests, so a newer one
// that is missing in it is gone. An older one can be there or not: only its age
// ends its preview.
func TestACutListStillEndsPreviews(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(300, "new", 1), pull(299, "listed", 2), pull(20, "old", 3)}
	f.settle(t)
	f.has(t, "new", "listed", "old")
	f.server.open[siteID], f.server.more = []hostaccounts.GitPull{pull(301, "newer", 4), pull(299, "listed", 2)}, true
	f.later(t, Interval)
	f.has(t, "new", "listed", "old")
	f.later(t, Interval)
	f.has(t, "newer", "listed", "old")
	f.later(t, MaxAge/2)
	f.has(t, "newer", "listed", "old")
	f.server.open[siteID][1].Commit = commit(5)
	f.later(t, Interval)
	f.later(t, MaxAge/2)
	f.has(t, "listed")
	if was := f.Get(siteID).Ended["old"]; was != (Ended{Number: 20, Commit: commit(3), Why: RemovingAge}) {
		t.Fatalf("ended %+v", f.Get(siteID).Ended)
	}
}

// A preview whose files came from other settings is made again at once, and
// so is one that could not be made with the ones before.
func TestAnotherFolderReachesThePreviews(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.server.packErr = &hostaccounts.FileError{Code: sitefiles.ErrTooLarge}
	f.settle(t)
	s := source
	for _, change := range []func(){func() { s.Folder = "site" }, func() { s.Into = "public_html/blog" }} {
		change()
		f.server.git[siteID], f.server.packErr, f.server.calls = s, nil, nil
		f.reopen(t)
		f.Look(siteID)
		f.settle(t)
		f.has(t, "a")
		if p := f.Get(siteID).Previews[0]; !slices.Contains(f.server.calls, "pack a") || p.Problem != nil || f.server.made != 1 {
			t.Fatalf("%+v: calls %q, preview %+v", s, f.server.calls, p)
		}
	}
	f.server.calls = nil
	f.later(t, Interval)
	if !slices.Equal(f.server.calls, []string{"pulls"}) {
		t.Fatalf("calls with the same settings: %q", f.server.calls)
	}
}

func TestASecondBranchAtTheCommitTakesNothingOver(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "feature", 1)}
	f.settle(t)
	domain := f.Get(siteID).Previews[0].Domain
	f.server.open[siteID] = []hostaccounts.GitPull{beside(8, "a-copy", 1, "feature")}
	for range 4 {
		f.later(t, Interval)
	}
	f.has(t, "feature")
	if p := f.Get(siteID).Previews[0]; p.Domain != domain || p.Number != 7 {
		t.Fatalf("preview %+v, was at %s", p, domain)
	}
	// The same after its preview was ended by hand.
	f.server.accounts = slices.DeleteFunc(f.server.accounts, func(a hostaccounts.Account) bool { return a.Domain == domain })
	for range 3 {
		f.later(t, Interval)
	}
	f.has(t)
	if w := f.Get(siteID).Ended["feature"]; w.Number != 7 || w.Why != EndedByHand {
		t.Fatalf("ended %+v", w)
	}
	f.server.open[siteID] = []hostaccounts.GitPull{pull(8, "a-copy", 1), pull(7, "feature", 2)}
	f.later(t, Interval)
	f.has(t, "a-copy", "feature")
}

// Two branches were at the pull request's commit at the first look, and the one
// it is not for was taken.
func TestAPreviewMovesToItsPullRequestsBranch(t *testing.T) {
	start := func(t *testing.T, more ...hostaccounts.GitPull) (*fixture, string) {
		f := newFixture(t)
		f.on(t, siteID)
		f.server.open[siteID] = append([]hostaccounts.GitPull{beside(7, "a-copy", 1, "feature")}, more...)
		f.settle(t)
		return f, f.Get(siteID).Previews[0].Domain
	}
	for name, at := range map[string]int{"the other branch goes": 1, "both move on": 2} {
		t.Run(name, func(t *testing.T) {
			f, domain := start(t)
			f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "feature", at)}
			for range 3 {
				f.later(t, Interval)
				f.has(t, "feature")
			}
			if p := f.Get(siteID).Previews[0]; p.Domain != domain || p.Commit != commit(at) || p.Missed != 0 || f.server.made != 1 {
				t.Fatalf("preview %+v, was at %s", p, domain)
			}
		})
	}
	t.Run("not to a branch with a preview", func(t *testing.T) {
		f, domain := start(t, pull(6, "menu", 2))
		f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "menu", 2)}
		f.later(t, Interval)
		f.later(t, Interval)
		f.has(t, "menu")
		if f.Get(siteID).Previews[0].Domain == domain {
			t.Fatal("the preview of another branch was replaced")
		}
	})
	t.Run("not to the website's own branch", func(t *testing.T) {
		f, _ := start(t)
		f.server.open[siteID] = []hostaccounts.GitPull{pull(7, source.Branch, 1)}
		f.later(t, Interval)
		if got := f.branches(siteID); !slices.Contains(got, "a-copy") {
			t.Fatalf("previews %v", got)
		}
	})
}

// The page said that the next commit brings the preview back, and another name
// for the same commit is none.
func TestAnEndedPreviewStaysSoUnderAnotherBranch(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{beside(7, "a-copy", 1, "feature")}
	f.settle(t)
	f.server.accounts = slices.DeleteFunc(f.server.accounts, func(a hostaccounts.Account) bool { return a.Domain == f.Get(siteID).Previews[0].Domain })
	f.later(t, Interval)
	f.has(t)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "feature", 1)}
	for range 3 {
		f.later(t, Interval)
		f.has(t)
	}
	if ended := f.Get(siteID).Ended; len(ended) != 1 || ended["feature"] != (Ended{Number: 7, Commit: commit(1), Why: EndedByHand}) {
		t.Fatalf("ended %+v", ended)
	}
	f.server.open[siteID][0].Commit = commit(2)
	f.later(t, Interval)
	f.has(t, "feature")
}

// slowList has something happen while the account list is on its way.
type slowList struct {
	*server
	during func()
}

func (s *slowList) List(ctx context.Context) ([]hostaccounts.Account, error) {
	if do := s.during; do != nil {
		s.during = nil
		do()
	}
	return s.server.List(ctx)
}

func TestTurnedOnAgainWhileItEnds(t *testing.T) {
	f := newFixture(t)
	slow := &slowList{server: f.server}
	f.config.Broker = slow
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	if err := f.TurnOff(siteID); err != nil {
		t.Fatal(err)
	}
	slow.during = func() { f.on(t, siteID) }
	f.settle(t)
	f.has(t, "a")
	if !f.Get(siteID).On {
		t.Fatal("turning previews on was lost")
	}
	// Once the removal has begun, a new preview follows it at once.
	old := f.Get(siteID).Previews[0].Domain
	if err := f.TurnOff(siteID); err != nil {
		t.Fatal(err)
	}
	f.step(context.Background())
	f.on(t, siteID)
	f.settle(t)
	f.has(t, "a")
	if f.Get(siteID).Previews[0].Domain == old {
		t.Fatal("the preview that was being removed is still there")
	}
}

func TestAnOldProblemGoesWithItsCommit(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	f.server.packErr = &hostaccounts.FileError{Code: sitefiles.ErrTooLarge}
	f.server.open[siteID][0].Commit = commit(2)
	f.later(t, Interval)
	if f.Get(siteID).Previews[0].Problem == nil {
		t.Fatal("no problem to begin with")
	}
	f.server.packErr = nil
	f.server.open[siteID][0].Commit = commit(1)
	f.later(t, Interval)
	f.has(t, "a")
	if p := f.Get(siteID).Previews[0]; p.Problem != nil {
		t.Fatalf("a ready preview with %+v", p.Problem)
	}
	f.server.open[siteID][0].Commit = commit(3)
	f.later(t, Interval)
	f.has(t, "a")
}

func TestAPreviewSuspendedByHandStaysSo(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1), pull(6, "b", 2)}
	f.settle(t)
	set := func(id, state string) {
		a, err := f.server.at(id, 0)
		if err != nil {
			t.Fatal(err)
		}
		a.State = state
		a.Revision++
		f.Look(id)
		f.settle(t)
	}
	shown := func(want ...bool) {
		t.Helper()
		for i, p := range f.Get(siteID).Previews {
			if p.Suspended != want[i] {
				t.Fatalf("%s is shown suspended: %v", p.Branch, p.Suspended)
			}
		}
	}
	id := f.Get(siteID).Previews[0].AccountID
	set(id, "suspended")
	shown(true, false)
	f.server.open[siteID][0].Commit = commit(3)
	f.later(t, Interval)
	if p := f.Get(siteID).Previews[0]; p.Problem != nil || f.server.shows[id] != commit(1) {
		t.Fatalf("a suspended preview was updated: %+v", p)
	}
	set(siteID, "suspended")
	shown(true, true)
	f.reopen(t)
	set(siteID, "active")
	shown(true, false)
	if a, _ := f.server.at(id, 0); a.State != "suspended" {
		t.Fatal("resuming the website resumed a preview that was suspended by hand")
	}
	set(id, "active")
	shown(false, false)
	f.has(t, "a", "b")
}

// The panel stops between its note and the change.
func TestSuspendingIsWrittenDownFirst(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	a, _ := f.server.at(siteID, 0)
	a.State = "suspended"
	f.server.fail = func(string) error { return hostaccounts.ErrUnavailable }
	f.Look(siteID)
	f.step(context.Background())
	f.server.fail = nil
	f.reopen(t)
	f.settle(t)
	if state := f.server.previews()[0].State; state != "suspended" {
		t.Fatalf("the preview is %s", state)
	}
	a.State = "active"
	f.Look(siteID)
	f.settle(t)
	if state := f.server.previews()[0].State; state != "active" {
		t.Fatalf("the preview is %s", state)
	}
}

// Without the note the panel would take its own suspension for one by hand, and
// never resume the preview.
func TestNothingIsSuspendedWithoutItsNote(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	a, _ := f.server.at(siteID, 0)
	a.State = "suspended"
	f.server.calls = nil
	kept := f.path() + ".kept"
	if err := errors.Join(os.Rename(f.path(), kept), os.Mkdir(f.path(), 0o700)); err != nil {
		t.Fatal(err)
	}
	f.Look(siteID)
	f.settle(t)
	if len(f.server.calls) != 0 || f.Get(siteID).Previews[0].Suspended {
		t.Fatalf("calls %q, preview %+v", f.server.calls, f.Get(siteID).Previews[0])
	}
	if err := errors.Join(os.Remove(f.path()), os.Rename(kept, f.path())); err != nil {
		t.Fatal(err)
	}
	f.later(t, Interval)
	if state := f.server.previews()[0].State; state != "suspended" {
		t.Fatalf("once it can be written the preview is %s", state)
	}
	a.State = "active"
	f.later(t, Interval)
	if state := f.server.previews()[0].State; state != "active" {
		t.Fatalf("with its website the preview is %s", state)
	}
}

func TestNewPreviewsADay(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	began := f.now
	for n := 1; n <= MaxPerDay; n++ {
		f.server.open[siteID] = []hostaccounts.GitPull{pull(n, fmt.Sprint("b", n), n)}
		f.later(t, Interval)
		f.later(t, Interval)
	}
	f.reopen(t)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(50, "late", 50), pull(MaxPerDay, fmt.Sprint("b", MaxPerDay), MaxPerDay)}
	f.later(t, Interval)
	f.has(t, fmt.Sprint("b", MaxPerDay))
	v := f.Get(siteID)
	if len(v.Waiting) != 1 || v.Waiting[0].Number != 50 || !v.Until.Equal(began.Add(Interval+24*time.Hour)) || f.server.made != MaxPerDay {
		t.Fatalf("waiting %+v until %v, %d made", v.Waiting, v.Until, f.server.made)
	}
	// A preview there is still follows its branch.
	f.server.open[siteID][1].Commit = commit(99)
	f.later(t, Interval)
	f.has(t, fmt.Sprint("b", MaxPerDay))
	f.now = v.Until
	f.later(t, 0)
	f.has(t, "late", fmt.Sprint("b", MaxPerDay))
	if v := f.Get(siteID); len(v.Waiting) != 0 || !v.Until.IsZero() {
		t.Fatalf("still waiting %+v", v)
	}
}

// An answer that cannot be this repository's list removes nothing.
func TestAListWithoutTheOwnBranchRemovesNothing(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	f.server.pullErr = &hostaccounts.FileError{Code: sitefiles.ErrGitOwnBranch}
	for range 20 {
		f.later(t, MaxAge/8)
	}
	f.has(t, "a")
	if p := f.Get(siteID).Problem; p == nil || p.Code != sitefiles.ErrGitOwnBranch {
		t.Fatalf("problem %+v", p)
	}
}

func TestARemovalThatFailsHasItsOwnProblem(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.server.packErr = &hostaccounts.FileError{Code: sitefiles.ErrTooLarge}
	f.settle(t)
	if err := f.TurnOff(siteID); err != nil {
		t.Fatal(err)
	}
	f.step(context.Background())
	if p := f.Get(siteID).Previews[0]; p.Removing == "" || p.Problem != nil {
		t.Fatalf("the problem of its making is told of its removal: %+v", p)
	}
	f.server.fail = func(string) error { return hostaccounts.ErrUnavailable }
	f.settle(t)
	if p := f.Get(siteID).Previews[0]; p.Problem == nil || p.Problem.Code != ProblemServer {
		t.Fatalf("%+v", p)
	}
}

// After the list was lost, the accounts it knew are named, and stay.
func TestPreviewsOnNoListAreNamed(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	lost := f.server.previews()[0]
	f.dir += "-new"
	f.reopen(t)
	var said []string
	f.config.Log = func(line string) { said = append(said, line) }
	f.server.listErr = hostaccounts.ErrUnavailable
	if f.nameUnknown(context.Background()) {
		t.Fatal("named without the accounts")
	}
	f.server.listErr = nil
	if !f.nameUnknown(context.Background()) || len(said) != 1 || !strings.Contains(said[0], lost.Username) || !strings.Contains(said[0], lost.Domain) {
		t.Fatalf("said %q", said)
	}
	f.on(t, siteID)
	f.settle(t)
	said = nil
	f.nameUnknown(context.Background())
	if len(said) != 1 || len(f.server.previews()) != 2 || f.Has(lost) {
		t.Fatalf("said %q, accounts %+v", said, f.server.previews())
	}
	for _, a := range f.server.previews() {
		if f.Has(a) == (a.ID == lost.ID) || !LooksLike("203.0.113.9", a) || LooksLike("203.0.113.10", a) || LooksLike("", a) {
			t.Errorf("%+v", a)
		}
	}
	for _, a := range []hostaccounts.Account{
		{Username: "pv01234567", Domain: "example.com"},
		{Username: "shopowner", Domain: lost.Domain},
		{Username: "pv01234567", Domain: "www." + lost.Domain},
	} {
		if LooksLike("203.0.113.9", a) {
			t.Errorf("taken for a preview: %+v", a)
		}
	}
}

func TestOnlyItsOwnAccountIsRemoved(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	// Another account has the name by now.
	for i := range f.server.accounts {
		if f.server.accounts[i].ID != siteID && f.server.accounts[i].ID != shopID {
			f.server.accounts[i].Domain = "customer.example.com"
		}
	}
	if err := f.TurnOff(siteID); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	if len(f.server.accounts) != 3 {
		t.Fatalf("accounts %+v", f.server.accounts)
	}
	// Nor is one that has both names, and is another account.
	f = newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	f.server.accounts[2].ID = strings.Repeat("c", 32)
	if err := f.TurnOff(siteID); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	if len(f.server.accounts) != 3 {
		t.Fatalf("accounts %+v", f.server.accounts)
	}
	// One with running programs is suspended first.
	f = newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	f.server.busy = 1
	if err := f.TurnOff(siteID); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	f.has(t)
}

// A commit that cannot be shown is not fetched every five minutes, and the
// next one is tried at once.
func TestACommitThatCannotBeShownWaitsForTheNext(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.server.packErr = &hostaccounts.FileError{Code: sitefiles.ErrTooLarge}
	f.settle(t)
	p := f.Get(siteID).Previews[0]
	if p.Problem == nil || p.Problem.Code != sitefiles.ErrTooLarge || p.Live != "" {
		t.Fatalf("preview %+v", p)
	}
	f.server.packErr = nil
	f.later(t, 2*maxInterval)
	f.has(t, "a not ready")
	f.server.open[siteID][0].Commit = commit(2)
	f.later(t, Interval)
	f.has(t, "a")
}

func TestAnOlderHelperIsNamed(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.pullErr = hostaccounts.ErrNotFound
	f.settle(t)
	if p := f.Get(siteID).Problem; p == nil || p.Code != ProblemOldHelper {
		t.Fatalf("problem %+v", p)
	}
}

func TestFolderOfTheWebsite(t *testing.T) {
	for into, want := range map[string][]string{
		"public_html/a/b": {"folder public_html", "folder public_html/a", "extract public_html/a/b"},
		"app/web":         {"remove app/web", "folder app", "extract app/web"},
	} {
		f := newFixture(t)
		s := source
		s.Into = into
		f.server.git[siteID] = s
		f.on(t, siteID)
		f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
		f.settle(t)
		got := slices.DeleteFunc(slices.Clone(f.server.calls), func(c string) bool { return !slices.Contains(want, c) })
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q", into, f.server.calls)
		}
	}
}

type certificates struct {
	err   error
	asked int
}

func (c *certificates) Secure(context.Context, string, string, uint64) (uint64, time.Time, error) {
	c.asked++
	return 0, time.Time{}, c.err
}

func TestACertificateIsAskedForAgainWithinAnHour(t *testing.T) {
	f := newFixture(t)
	c := &certificates{err: errors.New("rate limited")}
	f.certs = c
	f.reopen(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	f.has(t, "a")
	f.later(t, Interval)
	if c.asked != 1 || f.Get(siteID).Previews[0].Secure {
		t.Fatalf("asked %d times", c.asked)
	}
	c.err = nil
	f.later(t, maxInterval)
	f.later(t, maxInterval)
	if c.asked != 2 || !f.Get(siteID).Previews[0].Secure {
		t.Fatalf("asked %d times", c.asked)
	}
}

// No certificate authority reaches an address inside a private network.
func TestAPrivateAddressGetsNoCertificate(t *testing.T) {
	for address, want := range map[string]bool{"10.1.2.3": true, "192.168.1.9": true, "172.16.0.1": true, "100.64.0.1": true, "203.0.113.9": false, "": false} {
		if private(address) != want {
			t.Errorf("%q is private: %v", address, !want)
		}
	}
	f := newFixture(t)
	c := &certificates{}
	r, err := Open(Config{Dir: f.dir, Broker: f.server, Certificates: c, Address: "192.168.1.9", Now: func() time.Time { return f.now }})
	if err != nil {
		t.Fatal(err)
	}
	f.Runner = r
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	f.later(t, 2*maxInterval)
	f.has(t, "a")
	if c.asked != 0 || !f.Private() {
		t.Fatalf("asked for %d certificates", c.asked)
	}
}

func TestAddress(t *testing.T) {
	for address, want := range map[string]string{
		"203.0.113.9": ".203-0-113-9.sslip.io", "192.168.1.9": ".192-168-1-9.sslip.io", "127.0.0.1": "", "0.0.0.0": "", "": "", "2001:db8::1": "", "example.com": "",
	} {
		if got := addressSuffix(address); got != want {
			t.Errorf("%q: %q", address, got)
		}
	}
	f := newFixture(t)
	f.suffix = ""
	if err := f.TurnOn(siteID, "example.com"); !errors.Is(err, ErrNoAddress) {
		t.Fatal(err)
	}
}

func TestTheListIsPrivateAndChecked(t *testing.T) {
	f := newFixture(t)
	f.on(t, siteID)
	f.server.open[siteID] = []hostaccounts.GitPull{pull(7, "a", 1)}
	f.settle(t)
	path := filepath.Join(f.dir, fileName)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"username": "pv`, `"username": "xx`, 1),
		strings.Replace(string(raw), "sslip.io", "example.com", 1),
		strings.Replace(string(raw), `"version": 1`, `"version": 2`, 1),
		"{}", "",
	} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(Config{Dir: f.dir, Broker: f.server, Address: "203.0.113.9"}); !errors.Is(err, ErrUnreadable) {
			t.Errorf("read %.40q: %v", bad, err)
		}
	}
}
