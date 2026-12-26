package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/cpsource"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/whmsource"
	"sifruno/internal/whmsource/whmtest"
)

type whmMailFixture struct {
	copyFixture
	whm    *whmtest.Server
	logins *whmsource.Sessions
}

// whmMail is a website whose old server is connected with its WHM login.
func whmMail(t *testing.T, activity *activitylog.Store) whmMailFixture {
	t.Helper()
	f := whmMailFixture{mailCopyFixture(t, activity), whmtest.New(), whmsource.NewSessions()}
	t.Cleanup(f.whm.Close)
	f.whm.Added = "example.com"
	f.whm.Mail = map[string]string{"list_pops_with_disk": `[{"email":"info@example.com","_diskquota":0,"_diskused":0,"suspended_login":0}]`, "list_forwarders": `[{"dest":"team@example.com","forward":"person@a.example"}]`,
		"list_default_address": `[{"domain":"example.com","defaultaddress":"person@a.example"}]`, "list_domain_forwarders": `[]`, "list_auto_responders": `[]`, "list_lists": `[]`}
	f.b.connection.Via = hostaccounts.ViaWHM
	f.b.look = hostaccounts.MailMoveLook{Domain: "example.com", SourceHost: "old.example.net", SourceUser: whmtest.User, Mailboxes: []hostaccounts.OldMailbox{}, Others: []hostaccounts.OldMailDomain{}}
	f.signIn(whmsource.Login{Token: f.whm.Token})
	options := f.options(f.b)
	options.MigrationLogins = f.logins
	f.handler = New(options)
	return f
}

func (f whmMailFixture) signIn(login whmsource.Login) {
	f.t.Helper()
	c, err := whmsource.New(f.whm.Address(), login, f.whm.Fingerprint())
	if err != nil {
		f.t.Fatal(err)
	}
	f.logins.Put(testMove, c, "", time.Now().Add(time.Hour))
}

func (f whmMailFixture) look() *httptest.ResponseRecorder {
	return f.post("move/look", fmt.Sprintf(`{"expected_revision":%d,"migration":%q}`, f.site.Revision, testMove))
}

func (f whmMailFixture) bring() *httptest.ResponseRecorder {
	return f.post("move/mailboxes", f.body(`[{"name":"info","size_mb":1024,"password":"old"}]`))
}

// The broker gets what WHM says of the website's domain, anew for a look and
// for each request that brings mailboxes, and for a connection over SSH
// nothing: it asks there itself.
func TestWebsiteEmailMoveOverWHM(t *testing.T) {
	f := whmMail(t, nil)
	if w := f.look(); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	a := f.b.answers
	if a == nil {
		t.Fatal("the broker got no answers")
	}
	user, _, err := cpsource.ParseOwnerOf(a.Site, "example.com")
	boxes, _, err2 := cpsource.ParseMailboxes(a.Mailboxes)
	forwards, err3 := cpsource.ParseForwarders(a.Forwarders, "example.com")
	if err != nil || err2 != nil || err3 != nil || user != whmtest.User || len(boxes) != 1 || len(forwards) != 1 {
		t.Errorf("%s %v %v, %v %v %v", user, boxes, forwards, err, err2, err3)
	}
	asked := len(f.whm.MailCallList())
	if w := f.bring(); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if a = f.b.answers; a == nil || a.Site == nil || a.Mailboxes == nil || a.Forwarders != nil || !slices.Equal(f.whm.MailCallList()[asked:], []string{"list_pops_with_disk"}) {
		t.Errorf("%+v %q", a, f.whm.MailCallList()[asked:])
	}
	calls := len(f.whm.CallList())
	for name, change := range map[string]func(m *hostaccounts.Migration){
		"over SSH":                   func(m *hostaccounts.Migration) { m.Via = "" },
		"another server":             func(m *hostaccounts.Migration) { m.Via = hostaccounts.ViaServer },
		"an unconfirmed fingerprint": func(m *hostaccounts.Migration) { m.Pinned = "" },
	} {
		open := f.b.connection
		change(&f.b.connection)
		for _, ask := range []func() *httptest.ResponseRecorder{f.look, f.bring} {
			if w := ask(); w.Code != 200 || f.b.answers != nil || len(f.whm.CallList()) != calls {
				t.Errorf("%s: %d %+v", name, w.Code, f.b.answers)
			}
		}
		f.b.connection = open
	}
}

// Without the login nobody can look or bring, and the answer leads to signing
// in again. A copy of what is here goes on.
func TestWebsiteEmailMoveWithoutTheWHMLogin(t *testing.T) {
	f := whmMail(t, nil)
	both := func(status int, code, why, next string) {
		t.Helper()
		f.b.asked = nil
		for _, ask := range []func() *httptest.ResponseRecorder{f.look, f.bring} {
			f.refused(ask(), status, code, why, next)
		}
	}
	quiet := func() {
		t.Helper()
		if len(f.b.asked) != 0 {
			t.Errorf("the account service was asked: %q", f.b.asked)
		}
	}
	f.logins.Forget(testMove) // the panel was restarted
	both(409, "signed_out", "This panel no longer has the WHM login for the old server: it keeps it in memory only, and the panel restarted.", "Sign in to WHM again. What was brought and copied stays, and a copy that is on goes on.")
	quiet()
	f.read(f.post("move/copy", f.body(`["info"]`)))
	<-f.b.copying
	f.read(f.post("move/stop", `{}`))

	f.signIn(whmsource.Login{Token: strings.Repeat("Z", 32)}) // it was revoked
	both(409, "signed_out", "WHM on the old server refused the login.", "it is root's, not a reseller's, then sign in to WHM again.")
	quiet()

	f.signIn(whmsource.Login{Token: f.whm.Token})
	f.b.moveErr = &hostaccounts.MigrationError{Step: "cpanel_output", Detail: "The old server's list of mailboxes could not be read."}
	both(422, "", "WHM on the old server did not answer with the data cPanel documents.", "press Disconnect and connect over SSH as root.")
	// WHM could not say whose the domain is. Its own words are in the details.
	f.whm.Failing["domainuserdata"] = "The user data for person@a.example could not be read."
	f.b.moveErr = &hostaccounts.MigrationError{Step: "mail_domain", Detail: "The old server has no account with the domain example.com."}
	both(422, "", "The mailboxes could not be listed. The old server has no account with the domain example.com.", "Press Disconnect, then connect to the server that has this domain.")
	for _, ask := range []func() *httptest.ResponseRecorder{f.look, f.bring} {
		var p struct{ Technical string }
		if err := json.Unmarshal(ask().Body.Bytes(), &p); err != nil || p.Technical != "step mail_domain; the old server printed: The user data for (an address) could not be read." {
			t.Errorf("%q %v", p.Technical, err)
		}
	}
	delete(f.whm.Failing, "domainuserdata")
	f.b.moveErr = hostaccounts.ErrMailMoveEnded
	f.b.connectionErr = hostaccounts.ErrNotFound
	both(409, "ended", "The connection to the old server has ended", "Connect again.")
	f.b.moveErr, f.b.connectionErr = nil, nil

	f.whm.Close()
	both(422, "", "Sifruno could not reach WHM on the old server", "press Try again")
	quiet()
}

// signInAgain is the request that gives the open connection its login back.
func (f whmMailFixture) signInAgain(body map[string]any) *httptest.ResponseRecorder {
	return websiteRequest(f.handler, "POST", "/api/v1/websites/migrations/sources/"+testMove+"/login", body, f.cookie, f.csrf)
}

// Signing in again gives the open connection its login back. The account
// service is asked for the record and for nothing else (any other call of a
// move panics here), no key is made or removed on the old server, and the copies
// that are on over the connection, this website's or another's, go on.
func TestSignInToWHMAgain(t *testing.T) {
	f := whmMail(t, nil)
	ends := time.Now().Add(time.Minute)
	f.b.connection.Host, f.b.connection.ExpiresAt = f.whm.Address().Host, ends
	f.b.connection.PublicKey = "restrict ssh-ed25519 AAAA sifruno-migration-" + testMove
	f.whm.Keys["sifruno-migration-"+testMove+".pub"] = &whmtest.Key{Text: "ssh-ed25519 AAAA sifruno-migration-" + testMove, Authorized: true}
	f.whm.Keys["another.pub"] = &whmtest.Key{Text: "ssh-ed25519 BBBB sifruno-migration-" + strings.Repeat("b", 32), Authorized: true}
	port, other := f.whm.Address().Port, strings.Repeat("a", 32)
	f.b.sitesBroker.mu.Lock()
	second := f.b.accounts[0]
	second.ID = other
	f.b.accounts = append(f.b.accounts, second)
	f.b.sitesBroker.mu.Unlock()
	f.logins.Forget(testMove)
	f.read(f.post("move/copy", f.body(`["info"]`)))
	<-f.b.copying
	// Another website's waits for its turn.
	if err := f.copies.Start(other, testMove, []string{"desk"}, "admin"); err != nil {
		t.Fatal(err)
	}
	copies := func() string {
		mine, on := f.copies.State(f.site.AccountID)
		others, too := f.copies.State(other)
		return fmt.Sprintf("%v %+v, %v %+v", on, mine, too, others)
	}
	before := copies()
	f.b.asked = nil
	with := func(change map[string]any) map[string]any {
		body := map[string]any{"token": f.whm.Token, "port": port, "tls_fingerprint": f.whm.Fingerprint()}
		for name, value := range change {
			if body[name] = value; value == nil {
				delete(body, name)
			}
		}
		return body
	}
	kept := func(want bool) {
		t.Helper()
		if f.logins.Has(testMove) != want {
			t.Errorf("the panel holds a login: %v", !want)
		}
	}
	explained := func(body map[string]any, status int, why, next string) {
		t.Helper()
		f.refused(f.signInAgain(body), status, "", why, next)
		kept(false)
	}

	// The certificate comes first, and the login is not sent.
	w := f.signInAgain(with(map[string]any{"tls_fingerprint": nil}))
	var asked migrationLoginOutput
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &asked.Body) != nil || !asked.Body.ConfirmCertificate || asked.Body.Source != nil || asked.Body.Certificate.Fingerprint != f.whm.Fingerprint() {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	explained(with(map[string]any{"tls_fingerprint": strings.Repeat("AB:", 31) + "AB"}), 422, "WHM's certificate is not one this server can trust", "Compare the fingerprint")
	if len(f.whm.Headers()) != 0 {
		t.Fatal("the login was sent before the certificate was confirmed")
	}
	explained(with(map[string]any{"token": nil}), 422, "Give either", "sign in again")
	explained(with(map[string]any{"password": f.whm.Password}), 422, "Give either", "sign in again")
	explained(with(map[string]any{"port": 70000}), 422, "WHM's port must be", "Correct it")
	for _, field := range []string{"address", "host"} {
		if w = f.signInAgain(with(map[string]any{field: "https://elsewhere.example.net"})); w.Code != 422 || len(f.whm.Headers()) != 0 {
			t.Fatalf("a server from the page: %d %s", w.Code, w.Body)
		}
	}
	// Root's alone, and of the server that has the connection's key.
	explained(with(map[string]any{"token": strings.Repeat("Z", 32)}), 422, "WHM on the old server refused the login.", "it is root's, not a reseller's")
	mine := f.whm.Keys["sifruno-migration-"+testMove+".pub"]
	delete(f.whm.Keys, "sifruno-migration-"+testMove+".pub")
	explained(with(nil), 409, "WHM on 127.0.0.1 took the login, but Sifruno's key for this connection is not among root's SSH keys there, so the login was not kept.", "press Disconnect, then connect again")
	f.whm.Keys["sifruno-migration-"+testMove+".pub"] = mine
	// It was closed before, or while WHM was asked.
	f.b.connectionErr = hostaccounts.ErrNotFound
	explained(with(nil), 404, "That connection to the old server has ended", "Connect to the old server again.")
	f.b.connectionErr = nil
	f.b.reads = func(n int) {
		if n == 2 {
			f.b.connectionErr = hostaccounts.ErrNotFound
		}
	}
	explained(with(nil), 404, "That connection to the old server has ended", "Connect to the old server again.")
	f.b.reads, f.b.connectionErr = nil, nil
	for _, via := range []string{"", hostaccounts.ViaServer, hostaccounts.ViaArchive, hostaccounts.ViaMailFile} {
		f.b.connection.Via = via
		explained(with(nil), 409, "This connection was not made with the WHM login", "Reload")
	}
	f.b.connection.Via = hostaccounts.ViaWHM

	calls := len(f.whm.CallList())
	w = f.signInAgain(with(nil))
	var back migrationLoginOutput
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &back.Body) != nil || back.Body.ConfirmCertificate || back.Body.Source == nil || back.Body.Source.ID != testMove || !back.Body.Source.ExpiresAt.Equal(ends) || strings.Contains(w.Body.String(), f.whm.Token) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	kept(true)
	if made := f.whm.CallList()[calls:]; !slices.Equal(made, []string{"listsshkeys"}) || len(f.whm.Keys) != 2 || !mine.Authorized {
		t.Errorf("%q %v", made, f.whm.Keys)
	}
	if len(f.b.asked) != 0 {
		t.Errorf("the account service was asked: %q", f.b.asked)
	}
	if after := copies(); after != before || !strings.HasPrefix(after, "true ") || !strings.Contains(after, ", true ") {
		t.Errorf("the copies: %s, and before %s", after, before)
	}
	if w = f.look(); w.Code != 200 || f.b.answers == nil {
		t.Errorf("a look: %d %s", w.Code, w.Body)
	}
	f.b.stop <- struct{}{}
	select {
	case <-f.b.copying:
	case <-time.After(10 * time.Second):
		t.Fatal("the other website's copy did not get its turn")
	}
	f.b.mu.Lock()
	if last := f.b.asked[len(f.b.asked)-1]; !strings.HasPrefix(last, "copy "+other+" ") || !strings.Contains(last, "from="+testMove) {
		t.Errorf("the other website's copy: %q", last)
	}
	f.b.mu.Unlock()
	// It is there for the time that the connection has left.
	f.b.connection.ExpiresAt = time.Now().Add(50 * time.Millisecond)
	if w = f.signInAgain(with(map[string]any{"token": nil, "password": f.whm.Password})); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	time.Sleep(60 * time.Millisecond)
	kept(false)
	// It closes the connection as the first one would have.
	f.b.connection.ExpiresAt = ends
	if w = f.signInAgain(with(nil)); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if closed, err := f.logins.Finish(t.Context(), testMove, &migrationSpy{}, hostaccounts.MigrationFinishInput{}, "admin"); err != nil || !strings.Contains(closed.Detail, "deleted the key's file") || len(f.whm.Keys) != 1 {
		t.Errorf("%+v %v %v", closed, err, f.whm.Keys)
	}
	kept(false)
}

// Neither the login nor anything WHM says of people's mail is in an answer to
// the page, the log, the record of changes or the panel's files.
func TestWebsiteEmailMoveKeepsTheWHMLoginOut(t *testing.T) {
	dir := filepath.Join(realTempDir(t), "activity")
	store := openActivity(t, dir)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old); log.SetOutput(os.Stderr) })
	f := whmMail(t, store)
	said := ""
	ask := func() {
		for _, w := range []*httptest.ResponseRecorder{f.look(), f.bring(), f.post("move/copy", f.body(`["info"]`)), f.post("move/stop", `{}`)} {
			said += w.Body.String() + fmt.Sprint(w.Header())
		}
	}
	password := whmsource.Login{Password: f.whm.Password}
	f.b.connection.Host = f.whm.Address().Host
	again := func(login string) {
		for _, pin := range []string{f.whm.Fingerprint(), "", login} {
			said += f.signInAgain(map[string]any{"password": login, "port": f.whm.Address().Port, "tls_fingerprint": pin}).Body.String()
		}
	}
	again(f.whm.Password)
	again("wrong " + f.whm.Password)
	ask()
	f.signIn(password)
	ask()
	f.whm.Broken = `{"person@a.example":"` + f.whm.Token + ` ` + f.whm.Password + `"}`
	ask()
	f.whm.Broken = ""
	f.signIn(whmsource.Login{Password: "wrong " + f.whm.Password})
	ask()
	f.whm.Close()
	f.signIn(password)
	ask()
	store.Sync()
	places := map[string]string{"an answer": said, "the log": logged.String()}
	for name, root := range map[string]string{"the activity record": dir, "the list of copies": f.folder} {
		if err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				data, err := os.ReadFile(path)
				places[name] += string(data)
				return err
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(places["the activity record"], "bring-website-mailboxes") || !strings.Contains(places["the activity record"], "sign-in-migration-whm") || !strings.Contains(said, "whm_output") || !strings.Contains(said, "whm_login") || !strings.Contains(said, "whm_unreachable") {
		t.Fatalf("the search does not reach what it is for: %s", said)
	}
	basic := http.Request{Header: http.Header{}}
	basic.SetBasicAuth("root", f.whm.Password)
	for place, text := range places {
		for name, needle := range map[string]string{"the token": f.whm.Token, "the password": f.whm.Password, "the login's header": strings.TrimPrefix(basic.Header.Get("Authorization"), "Basic "), "an address": "person@"} {
			if strings.Contains(text, needle) {
				t.Errorf("%s holds %s", place, name)
			}
		}
	}
	if raw, err := json.Marshal(f.logins); err != nil || string(raw) != "{}" {
		t.Errorf("%s %v", raw, err)
	}
}
