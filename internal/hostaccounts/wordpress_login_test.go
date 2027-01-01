//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func (f *fakeNative) WordPressAdministrators(ctx context.Context, _ record) (wordPressFound, error) {
	f.wpReads++
	switch f.failure {
	case "wp-not-installed":
		return wordPressFound{}, ErrNotWordPress
	case "wp-login-start":
		return wordPressFound{}, &WordPressLoginError{Reason: WordPressLoginStart, Detail: "Error: no"}
	}
	if _, bounded := ctx.Deadline(); !bounded {
		return wordPressFound{}, ErrUnavailable
	}
	return f.wpFound, nil
}

const loginSecret = "a-secret-that-only-the-link-holds"

func loginSum(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func loginFor(a Account) WordPressLoginInput {
	return WordPressLoginInput{ExpectedRevision: a.Revision, SecretSHA256: loginSum(loginSecret)}
}

// loginStore is a store with a live WordPress website of one administrator,
// its public_html on the disk, and a clock the test moves.
func loginStore(t *testing.T) (*store, *fakeNative, Account, *time.Time) {
	t.Helper()
	s, f := webStore(t)
	a := liveSite(t, s, createFixture(t, s))
	if err := os.MkdirAll(a.PublicHTML, 0o750); err != nil {
		t.Fatal(err)
	}
	f.wpFound = wordPressFound{Address: "https://fixture.test", Administrators: []WordPressAdministrator{{7, "ada"}}}
	now := time.Now()
	s.wordPressLogins.now = func() time.Time { return now }
	return s, f, a, &now
}

// loginFiles are the sign-in files in the website, and loginRecords how many
// the store knows of.
func loginFiles(t *testing.T, a Account) []string {
	t.Helper()
	entries, err := os.ReadDir(a.PublicHTML)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "sifruno-login-") {
			out = append(out, e.Name())
		}
	}
	return out
}

func loginRecords(t *testing.T, s *store) (n int) {
	t.Helper()
	if err := s.db.View(func(tx *bolt.Tx) error {
		if b := tx.Bucket(wordPressLoginBucket); b != nil {
			n = b.Stats().KeyN
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func loginReason(err error) string {
	var failed *WordPressLoginError
	if errors.As(err, &failed) {
		return failed.Reason
	}
	return ""
}

func TestWordPressLoginPutsOneFileAndNoSecret(t *testing.T) {
	s, f, a, now := loginStore(t)
	before := recordFor(t, s, a.ID)
	got, err := s.wordPressLogin(context.Background(), a.ID, loginFor(a), "test operator")
	if err != nil {
		t.Fatal(err)
	}
	files := loginFiles(t, a)
	if len(files) != 1 || got.URL != "https://fixture.test/"+files[0] || got.User != (WordPressAdministrator{7, "ada"}) || got.Administrators != nil || !validWordPressLoginAnswer(got) {
		t.Fatalf("sign-in: %+v, files %v", got, files)
	}
	if left := got.EndsAt.Sub(*now); left > time.Minute || left < 58*time.Second {
		t.Fatalf("the link lasts %v", left)
	}
	body, err := os.ReadFile(filepath.Join(a.PublicHTML, files[0]))
	if err != nil || strings.Contains(string(body), loginSecret) {
		t.Fatalf("the file holds the secret: %v", err)
	}
	_, after, found := strings.Cut(string(body), "\n__halt_compiler();")
	var waiting map[string]any
	if !found || json.Unmarshal([]byte(after), &waiting) != nil || len(waiting) != 3 || waiting["secret_sha256"] != loginSum(loginSecret) || waiting["user"] != 7.0 || waiting["ends"] != float64(got.EndsAt.Unix()) {
		t.Fatalf("what waits in the file: %q", after)
	}
	if recordFor(t, s, a.ID) != before || len(s.fileRuns) != 0 || loginRecords(t, s) != 1 || f.wpReads != 1 {
		t.Fatal("a sign-in changed the account, held it, or kept no record")
	}
}

func TestWordPressLoginAsksWhich(t *testing.T) {
	s, f, a, _ := loginStore(t)
	f.wpFound.Administrators = []WordPressAdministrator{{7, "ada"}, {9, "bo b"}}
	in := loginFor(a)
	got, err := s.wordPressLogin(context.Background(), a.ID, in, "test operator")
	if err != nil || got.URL != "" || !slices.Equal(got.Administrators, f.wpFound.Administrators) || !validWordPressLoginAnswer(got) {
		t.Fatalf("two administrators: %+v %v", got, err)
	}
	if len(loginFiles(t, a)) != 0 || loginRecords(t, s) != 0 {
		t.Fatal("something was made before the choice")
	}
	in.UserID = 9
	if got, err = s.wordPressLogin(context.Background(), a.ID, in, "test operator"); err != nil || got.User.Login != "bo b" || len(loginFiles(t, a)) != 1 {
		t.Fatalf("the one chosen: %+v %v", got, err)
	}
	in.UserID = 8
	if _, err = s.wordPressLogin(context.Background(), a.ID, in, "test operator"); loginReason(err) != WordPressLoginUser || len(loginFiles(t, a)) != 1 {
		t.Fatalf("somebody who is no administrator: %v", err)
	}
}

func TestWordPressLoginRefusals(t *testing.T) {
	s, f, a, _ := loginStore(t)
	ctx := context.Background()
	good := f.wpFound
	in := loginFor(a)
	with := func(change func(*WordPressLoginInput)) WordPressLoginInput {
		out := in
		change(&out)
		return out
	}
	for name, tc := range map[string]struct {
		id    string
		in    WordPressLoginInput
		actor string
		want  error
	}{
		"bad account id":    {"../" + a.ID, in, "op", ErrInvalid},
		"no such account":   {strings.Repeat("0", 32), in, "op", ErrNotFound},
		"no revision":       {a.ID, with(func(i *WordPressLoginInput) { i.ExpectedRevision = 0 }), "op", ErrInvalid},
		"stale revision":    {a.ID, with(func(i *WordPressLoginInput) { i.ExpectedRevision++ }), "op", ErrConflict},
		"no hash":           {a.ID, with(func(i *WordPressLoginInput) { i.SecretSHA256 = loginSecret }), "op", ErrInvalid},
		"a negative user":   {a.ID, with(func(i *WordPressLoginInput) { i.UserID = -1 }), "op", ErrInvalid},
		"no actor":          {a.ID, in, "", ErrInvalid},
		"text in the actor": {a.ID, in, "op\nroot", ErrInvalid},
	} {
		if _, err := s.wordPressLogin(ctx, tc.id, tc.in, tc.actor); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	// What the store knows is refused before the website's code runs.
	s.installing = map[string]bool{a.ID: true}
	if _, err := s.wordPressLogin(ctx, a.ID, in, "op"); !errors.Is(err, ErrConflict) {
		t.Errorf("while WordPress is installed or updated: %v", err)
	}
	s.installing = nil
	s.apps = map[string]containerRecord{a.ID: {AccountID: a.ID, Settings: containerSettings{Image: "docker.io/library/nginx:1"}}}
	if _, err := s.wordPressLogin(ctx, a.ID, in, "op"); loginReason(err) != WordPressLoginContainer {
		t.Errorf("a website in a container: %v", err)
	}
	s.apps = nil
	s.web = nil
	if _, err := s.wordPressLogin(ctx, a.ID, in, "op"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("the web operation off: %v", err)
	}
	s.web = &WebOptions{ServerUser: "nobody"}
	if f.wpReads != 0 {
		t.Fatal("a refused sign-in ran the website's code")
	}
	f.failure = "wp-not-installed"
	if _, err := s.wordPressLogin(ctx, a.ID, in, "op"); !errors.Is(err, ErrNotWordPress) {
		t.Errorf("no WordPress: %v", err)
	}
	f.failure = "wp-login-start"
	if _, err := s.wordPressLogin(ctx, a.ID, in, "op"); loginReason(err) != WordPressLoginStart {
		t.Errorf("a WordPress that cannot start: %v", err)
	}
	f.failure = ""
	f.wpFound = wordPressFound{Address: good.Address}
	if _, err := s.wordPressLogin(ctx, a.ID, in, "op"); loginReason(err) != WordPressLoginNobody {
		t.Errorf("no administrator: %v", err)
	}
	for _, address := range []string{"https://other.test", "https://fixture.test.other.test", "https://ada@fixture.test", "https://fixture.test:8443", "ftp://fixture.test", "//fixture.test",
		"https://fixture.test/blog", "https://fixture.test?x", "https://fixture.test#x", "javascript:alert(1)", "https://fixture.test\\@other.test", "", "https://www.www.fixture.test", "https://wwwfixture.test", "https://www.fixture.test.other.test"} {
		f.wpFound = good
		f.wpFound.Address = address
		if got, err := s.wordPressLogin(ctx, a.ID, in, "op"); loginReason(err) != WordPressLoginAddress {
			t.Errorf("address %q: %+v %v", address, got, err)
		}
	}
	if len(loginFiles(t, a)) != 0 || loginRecords(t, s) != 0 || len(s.fileRuns) != 0 {
		t.Fatal("a refusal left a file, a record or a held place")
	}
	// The web server answers a name's www. form for the same website, listed or
	// not, and no other website can have it.
	f.wpFound = good
	f.wpFound.Address = "https://www.fixture.test"
	if got, err := s.wordPressLogin(ctx, a.ID, in, "op"); err != nil || !strings.HasPrefix(got.URL, "https://www.fixture.test/sifruno-login-") {
		t.Errorf("the www. form: %+v %v", got, err)
	}
	// An alias of the website is its own address, and http stays http.
	live, err := s.setSiteDomains(ctx, a.ID, SiteDomainsInput{Aliases: []string{"www.shop.test"}, Redirects: []SiteRedirect{}, ExpectedRevision: a.Revision, Reason: "x"}, "op")
	if err != nil {
		t.Fatal(err)
	}
	f.wpFound = good
	for address, want := range map[string]string{"http://WWW.shop.test/": "http://www.shop.test/", "https://shop.test": "https://shop.test/"} {
		f.wpFound.Address = address
		if got, err := s.wordPressLogin(ctx, a.ID, loginFor(live.Account), "op"); err != nil || !strings.HasPrefix(got.URL, want+"sifruno-login-") {
			t.Errorf("an alias, %s: %+v %v", address, got, err)
		}
	}
	if _, err := s.create(ctx, CreateInput{Username: "otheracct", Domain: "www.fixture.test", Reason: "x"}, "op"); !errors.Is(err, ErrConflict) {
		t.Errorf("another website with the www. form: %v", err)
	}
	suspended, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: live.Account.Revision, Reason: "x"}, "op")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.wordPressLogin(ctx, a.ID, loginFor(suspended), "op"); !errors.Is(err, ErrConflict) {
		t.Errorf("a suspended website: %v", err)
	}
}

func TestWordPressLoginKeepsARoomPerWebsite(t *testing.T) {
	s, _, a, now := loginStore(t)
	for range maxWaitingWordPressLogins {
		if _, err := s.wordPressLogin(context.Background(), a.ID, loginFor(a), "op"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.wordPressLogin(context.Background(), a.ID, loginFor(a), "op"); loginReason(err) != WordPressLoginWaiting || len(loginFiles(t, a)) != maxWaitingWordPressLogins {
		t.Fatalf("one more than there is room for: %v", err)
	}
	*now = now.Add(wordPressLoginKept)
	if err := s.sweepWordPressLogins(context.Background()); err != nil || len(loginFiles(t, a)) != 0 || loginRecords(t, s) != 0 {
		t.Fatalf("the sweep: %v, left %v", err, loginFiles(t, a))
	}
}

// The website's own user can put anything anywhere in its home. Whatever is at
// the file's name is neither written through nor taken away.
func TestWordPressLoginNeverTouchesWhatIsPlanted(t *testing.T) {
	id := strings.Repeat("ab", 16)
	for name, plant := range map[string]func(t *testing.T, path, outside string) error{
		"a link to a file":     func(_ *testing.T, path, outside string) error { return os.Symlink(outside, path) },
		"a link to nothing":    func(_ *testing.T, path, outside string) error { return os.Symlink(outside+"-none", path) },
		"somebody else's file": func(_ *testing.T, path, _ string) error { return os.WriteFile(path, []byte("mine"), 0o644) },
		"a folder":             func(_ *testing.T, path, _ string) error { return os.Mkdir(path, 0o755) },
	} {
		t.Run(name, func(t *testing.T) {
			s, _, a, now := loginStore(t)
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(a.PublicHTML, wordPressLoginName(id))
			if err := plant(t, path, outside); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Lstat(path)
			s.wordPressLogins.newID = func() (string, error) { return id, nil }
			if got, err := s.wordPressLogin(context.Background(), a.ID, loginFor(a), "op"); loginReason(err) != WordPressLoginFile {
				t.Fatalf("a sign-in over it: %+v %v", got, err)
			}
			*now = now.Add(time.Hour)
			if err := s.sweepWordPressLogins(context.Background()); err != nil || loginRecords(t, s) != 0 {
				t.Fatalf("the sweep: %v", err)
			}
			after, err := os.Lstat(path)
			if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() {
				t.Fatalf("what was planted changed: %v", err)
			}
			if raw, _ := os.ReadFile(outside); string(raw) != "outside" {
				t.Fatalf("the file behind the link was written: %q", raw)
			}
			if _, err := os.Lstat(outside + "-none"); err == nil {
				t.Fatal("a file was made through the link")
			}
		})
	}
	t.Run("public_html is a link", func(t *testing.T) {
		s, _, a, now := loginStore(t)
		elsewhere := t.TempDir()
		if err := errors.Join(os.Remove(a.PublicHTML), os.Symlink(elsewhere, a.PublicHTML)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.wordPressLogin(context.Background(), a.ID, loginFor(a), "op"); loginReason(err) != WordPressLoginFile {
			t.Fatalf("through a link: %v", err)
		}
		// Made a link after the sign-in was: its file is not looked for there.
		if err := errors.Join(os.Remove(a.PublicHTML), os.Mkdir(a.PublicHTML, 0o750)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.wordPressLogin(context.Background(), a.ID, loginFor(a), "op"); err != nil {
			t.Fatal(err)
		}
		there := filepath.Join(elsewhere, loginFiles(t, a)[0])
		if err := errors.Join(os.WriteFile(there, []byte("mine"), 0o644), os.RemoveAll(a.PublicHTML), os.Symlink(elsewhere, a.PublicHTML)); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Hour)
		if err := s.sweepWordPressLogins(context.Background()); err != nil || loginRecords(t, s) != 0 {
			t.Fatalf("the sweep: %v", err)
		}
		if raw, _ := os.ReadFile(there); string(raw) != "mine" {
			t.Fatal("the sweep followed a link")
		}
	})
}

func TestWordPressLoginFileIsAlwaysTakenAway(t *testing.T) {
	ctx := context.Background()
	t.Run("unused, and only when its time is over", func(t *testing.T) {
		s, _, a, now := loginStore(t)
		if _, err := s.wordPressLogin(ctx, a.ID, loginFor(a), "op"); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(wordPressLoginKept - time.Second)
		if err := s.sweepWordPressLogins(ctx); err != nil || len(loginFiles(t, a)) != 1 {
			t.Fatalf("a sweep too early: %v", err)
		}
		*now = now.Add(time.Second)
		if err := s.sweepWordPressLogins(ctx); err != nil || len(loginFiles(t, a)) != 0 || loginRecords(t, s) != 0 {
			t.Fatalf("a sweep after its time: %v", err)
		}
	})
	t.Run("after a restart, also one stopped before its answer", func(t *testing.T) {
		s, f, opts := setupStore(t)
		s.web = &WebOptions{ServerUser: "nobody"}
		a := liveSite(t, s, createFixture(t, s))
		if err := os.MkdirAll(a.PublicHTML, 0o750); err != nil {
			t.Fatal(err)
		}
		f.wpFound = wordPressFound{Address: "https://fixture.test", Administrators: []WordPressAdministrator{{7, "ada"}}}
		f.files.mute = true
		if _, err := s.wordPressLogin(ctx, a.ID, loginFor(a), "op"); !errors.Is(err, ErrUnavailable) || len(loginFiles(t, a)) != 1 {
			t.Fatalf("a helper that ended before its answer: %v", err)
		}
		f.files.mute = false
		if err := s.close(); err != nil {
			t.Fatal(err)
		}
		again, err := openStore(ctx, opts, f)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { again.close() })
		again.web = &WebOptions{ServerUser: "nobody"}
		again.wordPressLogins.now = func() time.Time { return time.Now().Add(wordPressLoginKept) }
		run, stop := context.WithCancel(ctx)
		defer stop()
		go again.expireWordPressLogins(run, time.Hour)
		for range 100 {
			if loginRecords(t, again) == 0 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if len(loginFiles(t, a)) != 0 || loginRecords(t, again) != 0 {
			t.Fatal("a restarted broker left the file")
		}
	})
	t.Run("from a suspended website, and again after a failure", func(t *testing.T) {
		s, f, a, now := loginStore(t)
		if _, err := s.wordPressLogin(ctx, a.ID, loginFor(a), "op"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "x"}, "op"); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Hour)
		f.files.fail = true
		if err := s.sweepWordPressLogins(ctx); err == nil || loginRecords(t, s) != 1 {
			t.Fatalf("a helper that does not run: %v", err)
		}
		f.files.fail = false
		if err := s.sweepWordPressLogins(ctx); err != nil || len(loginFiles(t, a)) != 0 || loginRecords(t, s) != 0 {
			t.Fatalf("the next sweep: %v", err)
		}
	})
	t.Run("with its account", func(t *testing.T) {
		s, _, a, now := loginStore(t)
		if _, err := s.wordPressLogin(ctx, a.ID, loginFor(a), "op"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.delete(ctx, a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "x"}, "op"); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Hour)
		if err := s.sweepWordPressLogins(ctx); err != nil || loginRecords(t, s) != 0 {
			t.Fatalf("a deleted website: %v", err)
		}
	})
}

func TestReadWordPressLogin(t *testing.T) {
	line := `sifruno-login:{"address":"https:\/\/fixture.test","administrators":[{"id":1,"login":"ada"},{"id":2,"login":"b\u0000"},{"id":0,"login":"x"},{"id":1,"login":"twice"},{"id":3,"login":"\u202eadmin"},{"id":4,"login":"عالم"}]}`
	got, err := readWordPressLogin([]byte("noise\n"+`sifruno-login:{"address":"https:\/\/other.test"}`+"\n"+line+"\nmore noise"), 0, nil)
	if err != nil || got.Address != "https://fixture.test" || got.More || !slices.Equal(got.Administrators, []WordPressAdministrator{{1, "ada"}, {4, "عالم"}}) {
		t.Fatalf("read: %+v %v", got, err)
	}
	many := make([]WordPressAdministrator, maxWordPressAdministrators+1)
	for i := range many {
		many[i] = WordPressAdministrator{int64(i + 1), "u"}
	}
	raw, _ := json.Marshal(map[string]any{"address": "x", "administrators": many})
	if got, err = readWordPressLogin(append([]byte("\nsifruno-login:"), raw...), 0, nil); err != nil || !got.More || len(got.Administrators) != maxWordPressAdministrators {
		t.Fatalf("a long list: %d %v %v", len(got.Administrators), got.More, err)
	}
	for name, tc := range map[string]struct {
		out    string
		code   int
		err    string
		reason string
	}{
		"nothing printed":   {"", 0, "", WordPressLoginStart},
		"no line of ours":   {"ok\n", 0, "", WordPressLoginStart},
		"not JSON":          {"\nsifruno-login:{", 0, "", WordPressLoginStart},
		"an ID as text":     {"\n" + `sifruno-login:{"administrators":[{"id":"1","login":"a"}]}`, 0, "", WordPressLoginStart},
		"a fatal error":     {"\n" + line, 1, "PHP Notice: x\nError: There has been a critical error.\nUncaught Error: no_such() in a.php:1\n" + strings.Repeat("#1 trace\n", 200), WordPressLoginStart},
		"not WordPress":     {"", 1, "Error: This does not seem to be a WordPress installation.\n", ""},
		"no tables in it":   {"", 1, "Error: The site you have requested is not installed.\n", ""},
		"a database failed": {"", 1, "Error: Error establishing a database connection.", WordPressLoginStart},
	} {
		_, err := readWordPressLogin([]byte(tc.out), tc.code, []byte(tc.err))
		if loginReason(err) != tc.reason || tc.reason == "" && !errors.Is(err, ErrNotWordPress) {
			t.Errorf("%s: %v", name, err)
		}
		if name == "a fatal error" {
			if d := err.(*WordPressLoginError).Detail; !strings.HasPrefix(d, "Error: There has") || !strings.Contains(d, "no_such() in a.php:1") || len(d) > 512 {
				t.Errorf("the detail: %q", d)
			}
		}
	}
	// Without the website's plugins and theme, with its domain for a
	// wp-config.php that asks for it, and not by --url.
	want := []string{"--exec=$_SERVER['HTTP_HOST'] = $_SERVER['SERVER_NAME'] = 'fixture.test';", "eval", wordPressLoginScript, "--skip-plugins", "--skip-themes"}
	if args := wordPressLoginArgs("fixture.test"); !slices.Equal(args, want) {
		t.Errorf("the run's arguments: %q", args)
	}
}

func TestWordPressLoginHTTPContract(t *testing.T) {
	s, f, a, _ := loginStore(t)
	h := handler(s)
	post := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+a.ID+"/wordpress-login", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	body, _ := json.Marshal(map[string]any{"actor": "test operator", "input": loginFor(a)})
	for _, more := range []string{`"path":"x.php",`, `"secret":"x",`, `"code":"phpinfo();",`, `"user_id":"1",`, `"user_id":1.5,`, `"expected_revision":1,`} {
		if rec := post(strings.Replace(string(body), `"expected_revision"`, more+`"expected_revision"`, 1)); rec.Code != 400 {
			t.Errorf("with %s: %d", more, rec.Code)
		}
	}
	if len(loginFiles(t, a)) != 0 {
		t.Fatal("a refused request made a file")
	}
	rec := post(string(body))
	var got WordPressLogin
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || !validWordPressLoginAnswer(got) {
		t.Fatalf("a sign-in over HTTP: %d %s", rec.Code, rec.Body)
	}
	f.failure = "wp-login-start"
	var failure struct{ Error, Reason, Detail string }
	if rec = post(string(body)); rec.Code != 422 || json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure != (struct{ Error, Reason, Detail string }{"wordpress_login_failed", "start", "Error: no"}) {
		t.Fatalf("a failure over HTTP: %d %s", rec.Code, rec.Body)
	}
}

func TestWordPressLoginClientChecks(t *testing.T) {
	c, ok := NewClient("").(WordPressLoginService)
	if !ok {
		t.Fatal("the client makes no WordPress sign-ins")
	}
	id, sum := strings.Repeat("a", 32), loginSum("x")
	for name, tc := range map[string]struct {
		id    string
		in    WordPressLoginInput
		actor string
		want  error
	}{
		"bad id":       {"../x", WordPressLoginInput{1, sum, 0}, "op", ErrInvalid},
		"no revision":  {id, WordPressLoginInput{0, sum, 0}, "op", ErrInvalid},
		"the secret":   {id, WordPressLoginInput{1, "x", 0}, "op", ErrInvalid},
		"no actor":     {id, WordPressLoginInput{1, sum, 0}, "", ErrInvalid},
		"a valid call": {id, WordPressLoginInput{1, sum, 0}, "op", ErrUnavailable},
	} {
		if _, err := c.WordPressLogin(context.Background(), tc.id, tc.in, tc.actor); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	page := "/" + wordPressLoginName(id)
	ada, soon := WordPressAdministrator{1, "ada"}, time.Now()
	for address, want := range map[string]bool{"https://a.test" + page: true, "http://a.test" + page: true, "https://a.test" + page + "?x": false, "https://a.test" + page + "#x": false,
		"https://a.test:1" + page: false, "https://b@a.test" + page: false, "ftp://a.test" + page: false, "https://a.test/x.php": false, "https://a.test/x" + page: false, "https:" + page: false} {
		if validWordPressLoginAnswer(WordPressLogin{URL: address, User: ada, EndsAt: soon}) != want {
			t.Errorf("answer %q: want %v", address, want)
		}
	}
	for name, a := range map[string]WordPressLogin{"nothing": {}, "a choice of one": {Administrators: []WordPressAdministrator{ada}}, "no name": {URL: "https://a.test" + page, EndsAt: soon}, "no end": {URL: "https://a.test" + page, User: ada}} {
		if validWordPressLoginAnswer(a) {
			t.Errorf("%s passed", name)
		}
	}
}

// fakeWordPress stands in for WordPress where the file loads it. mode picks
// what the website's own code does first.
const fakeWordPress = `<?php
if (!defined('WP_INSTALLING') || !empty($_POST) || !empty($_REQUEST)) { die('the plugins would load, or the secret is there'); }
echo 'NOISE';
switch (trim((string) @file_get_contents(__DIR__ . '/mode'))) {
  case 'empties': while (ob_get_level() && @ob_end_clean()); echo 'NOISE'; break;
  case 'sends': @ob_end_flush(); flush(); echo 'NOISE'; break;
  case 'dies': die('NOISE');
  case 'fails': no_such_function();
  case 'leaves': header('Location: https://other.test/'); setcookie('theirs', 'x'); register_shutdown_function(function () { echo 'NOISE'; }); exit;
}
function get_userdata($id) { return array(7 => (object) array('ID' => 7, 'roles' => array('administrator')), 8 => (object) array('ID' => 8, 'roles' => array('editor')))[$id] ?? false; }
function is_ssl() { return ($_SERVER['HTTPS'] ?? '') === 'on'; }
function force_ssl_admin() { return file_exists(__DIR__ . '/forced'); }
function wp_set_auth_cookie($id, $remember, $secure) { setcookie('wordpress_logged_in', 'user-' . $id, 0, '/', '', $secure, true); file_put_contents(__DIR__ . '/signed-in', "$id\n", FILE_APPEND | LOCK_EX); }
function admin_url() { return 'https://fixture.test/wp-admin/'; }
`

// The file itself, as the broker puts it into a website, in PHP's own web
// server with four requests at a time.
func TestWordPressLoginPageSignsInOnce(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("no php on PATH; the dev VM proof runs the page under lsphp")
	}
	s, f, a, now := loginStore(t)
	*now = time.Now()
	in := func(name string) string { return filepath.Join(a.PublicHTML, name) }
	if err := os.WriteFile(in("wp-load.php"), []byte(fakeWordPress), 0o644); err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	free.Close()
	server := exec.Command(php, "-n", "-d", "memory_limit=64M", "-d", "max_execution_time=20", "-d", "display_errors=1", "-S", addr, "-t", a.PublicHTML)
	server.Env = append(os.Environ(), "PHP_CLI_SERVER_WORKERS=4")
	server.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-server.Process.Pid, syscall.SIGKILL); _ = server.Wait() })
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 20 * time.Second}
	call := func(method, page string, form url.Values) (*http.Response, string, error) {
		req, _ := http.NewRequest(method, "http://"+addr+page, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := client.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		return res, string(raw), err
	}
	do := func(method, page string, form url.Values) (*http.Response, string) {
		t.Helper()
		res, body, err := call(method, page, form)
		for i := 0; i < 50 && err != nil; i++ {
			time.Sleep(100 * time.Millisecond)
			res, body, err = call(method, page, form)
		}
		if err != nil {
			t.Fatal(err)
		}
		return res, body
	}
	press := func() string {
		t.Helper()
		got, err := s.wordPressLogin(context.Background(), a.ID, loginFor(a), "op")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(got.URL)
		return u.Path
	}
	secret := url.Values{"secret": {loginSecret}}
	signedIn := func() int { raw, _ := os.ReadFile(in("signed-in")); return strings.Count(string(raw), "\n") }
	over := func(name string, res *http.Response, body string) {
		t.Helper()
		if res.StatusCode != 403 || !strings.Contains(body, "This sign-in link no longer works") || !strings.Contains(body, `press "WordPress admin" again`) || res.Header.Get("Set-Cookie") != "" {
			t.Errorf("%s: %d %s", name, res.StatusCode, body)
		}
	}
	quiet := func(name string, res *http.Response) {
		t.Helper()
		if res.Header.Get("Cache-Control") != "no-store, private" || res.Header.Get("X-LiteSpeed-Cache-Control") != "no-cache" || res.Header.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: headers %v", name, res.Header)
		}
	}

	page := press()
	res, body := do("GET", page, nil)
	policy := res.Header.Get("Content-Security-Policy")
	_, nonce, _ := strings.Cut(policy, "script-src 'nonce-")
	nonce, _, _ = strings.Cut(nonce, "'")
	if quiet("the page", res); res.StatusCode != 200 || len(nonce) != 32 || !strings.Contains(body, `<script data-cfasync="false" nonce="`+nonce+`">`) || !strings.Contains(body, `<form method="post">`) || !strings.Contains(policy, "default-src 'none'") || !strings.Contains(policy, "form-action 'self'") {
		t.Fatalf("the page that sends the secret: %d %s %s", res.StatusCode, policy, body)
	}
	res, body = do("POST", page, secret)
	if quiet("the sign-in", res); res.StatusCode != 303 || res.Header.Get("Location") != "https://fixture.test/wp-admin/" || !strings.Contains(res.Header.Get("Set-Cookie"), "wordpress_logged_in=user-7") || body != "" {
		t.Fatalf("the sign-in: %d %v %s", res.StatusCode, res.Header, body)
	}
	res, body = do("POST", page, secret)
	over("a second use", res, body)
	quiet("a second use", res)
	res, body = do("GET", page, nil)
	over("the page of a used link", res, body)
	if raw, err := os.ReadFile(in(page)); err != nil || strings.Contains(string(raw), loginSum(loginSecret)) || !strings.HasSuffix(string(raw), "__halt_compiler();") {
		t.Errorf("the used file still holds its hash: %v", err)
	}

	page = press()
	res, body = do("POST", page, url.Values{"secret": {loginSecret + "x"}})
	over("a changed secret", res, body)
	res, body = do("POST", page, secret)
	over("the right one after it", res, body)
	for name, form := range map[string]url.Values{"none": nil, "an array": {"secret[]": {loginSecret}}, "the hash": {"secret": {loginSum(loginSecret)}}} {
		res, body = do("POST", press(), form)
		over(name, res, body)
	}
	*now = time.Now().Add(-wordPressLoginLife)
	page = press()
	*now = time.Now()
	res, body = do("POST", page, secret)
	over("after its end", res, body)
	if signedIn() != 1 {
		t.Fatalf("%d sign-ins after the refusals", signedIn())
	}

	// While one request holds the file, another waits, then finds what the
	// first one left: nothing.
	page = press()
	held, err := os.OpenFile(in(page), os.O_RDWR, 0)
	if err != nil || syscall.Flock(int(held.Fd()), syscall.LOCK_EX) != nil {
		t.Fatal(err)
	}
	second := make(chan int, 1)
	go func() {
		res, _, err := call("POST", page, secret)
		if err != nil {
			second <- 0
			return
		}
		second <- res.StatusCode
	}()
	select {
	case code := <-second:
		t.Fatalf("a second request did not wait for the first: %d", code)
	case <-time.After(300 * time.Millisecond):
	}
	if err := errors.Join(held.Truncate(int64(len(bytes.TrimSpace(wordPressLoginPage)))), held.Close()); err != nil {
		t.Fatal(err)
	}
	if code := <-second; code != 403 || signedIn() != 1 {
		t.Fatalf("the second request after the first: %d, %d sign-ins", code, signedIn())
	}

	// Four at once, ten times: one wins.
	for round := range 10 {
		page = press()
		codes := [4]int{}
		var all sync.WaitGroup
		for i := range codes {
			all.Go(func() {
				if res, _, err := call("POST", page, secret); err == nil {
					codes[i] = res.StatusCode
				}
			})
		}
		all.Wait()
		slices.Sort(codes[:])
		if codes != [4]int{303, 403, 403, 403} || signedIn() != 2+round {
			t.Fatalf("four at once: %v, %d sign-ins", codes, signedIn())
		}
		*now = now.Add(wordPressLoginKept)
		if err := s.sweepWordPressLogins(context.Background()); err != nil {
			t.Fatal(err)
		}
		*now = time.Now()
	}

	// Whatever the website's own code does, its output is not in the answer,
	// and a sign-in it stopped is a page that says so.
	before := signedIn()
	for mode, status := range map[string]int{"empties": 303, "sends": 200, "dies": 500, "fails": 500, "leaves": 500} {
		if err := os.WriteFile(in("mode"), []byte(mode), 0o644); err != nil {
			t.Fatal(err)
		}
		res, body = do("POST", press(), secret)
		stopped := strings.Contains(body, "WordPress could not start") && res.Header.Get("Set-Cookie") == "" && res.Header.Get("Location") == ""
		if res.StatusCode != status || strings.Contains(body, "NOISE") || stopped != (status != 303) {
			t.Errorf("a website that %s: %d %v %s", mode, res.StatusCode, res.Header, body)
		}
	}
	if signedIn() != before+1 {
		t.Errorf("%d sign-ins, %d before", signedIn(), before)
	}
	_ = os.Remove(in("mode"))

	// Where wp-admin wants https, it reads the secure cookie: also when https
	// ends at a proxy and this request looks like plain http.
	for _, forced := range []bool{false, true} {
		if forced {
			if err := os.WriteFile(in("forced"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		res, _ = do("POST", press(), secret)
		if cookies := res.Cookies(); res.StatusCode != 303 || len(cookies) != 1 || cookies[0].Secure != forced {
			t.Errorf("https wanted %v: %d %v", forced, res.StatusCode, cookies)
		}
	}

	// Somebody who is no administrator any more.
	f.wpFound.Administrators = []WordPressAdministrator{{8, "eve"}}
	if res, body = do("POST", press(), secret); res.StatusCode != 403 || !strings.Contains(body, "WordPress has no such administrator") || res.Header.Get("Set-Cookie") != "" {
		t.Errorf("an editor: %d %s", res.StatusCode, body)
	}
}
