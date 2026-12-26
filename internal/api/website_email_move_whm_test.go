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
	f.b.moveErr = hostaccounts.ErrMailMoveEnded
	f.b.connectionErr = hostaccounts.ErrNotFound
	both(409, "ended", "The connection to the old server has ended", "Connect again.")
	f.b.moveErr, f.b.connectionErr = nil, nil

	f.whm.Close()
	both(422, "", "Sifruno could not reach WHM on the old server", "press Try again")
	quiet()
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
	if !strings.Contains(places["the activity record"], "bring-website-mailboxes") || !strings.Contains(said, "whm_output") || !strings.Contains(said, "whm_login") || !strings.Contains(said, "whm_unreachable") {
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
