//go:build linux

package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	testMailPassword  = "Correct-horse-77-staple"
	testMailPassword2 = "Third-horse-55-candle"
)

func emailTestStore(t *testing.T) (*store, *fakeStalwart, Account) {
	t.Helper()
	s, _, _ := setupStore(t)
	p, f := stalwartFixture(t)
	s.mail = p
	return s, f, createFixture(t, s)
}

func enableEmailFixture(t *testing.T, s *store, a Account, allowance uint32) EmailDomain {
	t.Helper()
	e, err := s.enableEmail(context.Background(), a.ID, EnableEmailInput{a.Revision, allowance}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func createBox(t *testing.T, s *store, a Account, name string, mb uint32) {
	t.Helper()
	if _, err := s.createMailbox(context.Background(), a.ID, CreateMailboxInput{a.Revision, name, testMailPassword, mb}, "test operator"); err != nil {
		t.Fatal(err)
	}
}

// anyVersion has the form of an EmailDomain's Version, and is no one's.
var anyVersion = strings.Repeat("0", 32)

// seen is the version a page that is read now shows.
func seen(t *testing.T, s *store, a Account) string {
	t.Helper()
	e, err := s.email(context.Background(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	return e.Version
}

// emailActionsOf are the journal's actions, oldest first, with the mailbox.
func emailActionsOf(t *testing.T, s *store, id string) []string {
	t.Helper()
	events, err := s.emailEvents(id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, strings.TrimSuffix(e.Action+" "+e.Mailbox, " "))
	}
	return out
}

// The panel's client against the broker's routes and a Stalwart, over one
// account's whole email.
func TestEmailThroughTheRoutes(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	h := handler(s)
	var answers strings.Builder
	c := &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		answers.Write(w.Body.Bytes())
		return w.Result(), nil
	})}}
	e, err := c.Email(ctx, a.ID)
	if err != nil || !e.Available || e.Hosted || e.Domain != a.Domain {
		t.Fatalf("%+v %v", e, err)
	}
	e, err = c.EnableEmail(ctx, a.ID, EnableEmailInput{a.Revision, 200}, "test operator")
	if err != nil || !e.Hosted || e.MailHost != "mail.fixture.test" || e.AllowanceMB != 200 || len(e.Records) != 5 || len(e.Mailboxes) != 0 {
		t.Fatalf("%+v %v", e, err)
	}
	if _, err = c.CreateMailbox(ctx, a.ID, CreateMailboxInput{a.Revision, "info", testMailPassword, 100}, "test operator"); err != nil {
		t.Fatal(err)
	}
	e, err = c.CreateMailbox(ctx, a.ID, CreateMailboxInput{a.Revision, "sales", testMailPassword, 100}, "test operator")
	if err != nil || len(e.Mailboxes) != 2 || e.Mailboxes[0].Name != "info" || e.Mailboxes[1].QuotaMB != 100 {
		t.Fatalf("%+v %v", e, err)
	}
	refused := func(want error, _ EmailDomain, err error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Errorf("want %v, got %v", want, err)
		}
	}
	var got EmailDomain
	got, err = c.CreateMailbox(ctx, a.ID, CreateMailboxInput{a.Revision, "info", testMailPassword, 50}, "test operator")
	refused(ErrMailboxTaken, got, err)
	got, err = c.CreateMailbox(ctx, a.ID, CreateMailboxInput{a.Revision, "more", testMailPassword, 50}, "test operator")
	refused(ErrEmailAllowance, got, err)
	got, err = c.SetMailboxQuota(ctx, a.ID, MailboxQuotaInput{a.Revision, "info", 101}, "test operator")
	refused(ErrEmailAllowance, got, err)
	got, err = c.SetEmailAllowance(ctx, a.ID, EmailAllowanceInput{a.Revision, 199}, "test operator")
	refused(ErrEmailAllowance, got, err)
	got, err = c.DeleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "nobody"}, "test operator")
	refused(ErrMailboxNotFound, got, err)
	got, err = c.DisableEmail(ctx, a.ID, DisableEmailInput{a.Revision, "other.test"}, "test operator")
	refused(ErrInvalid, got, err)
	got, err = c.DeleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision + 1, seen(t, s, a), "info"}, "test operator")
	refused(ErrConflict, got, err)
	got, err = c.EnableEmail(ctx, a.ID, EnableEmailInput{a.Revision, 200}, "test operator")
	refused(ErrEmailDomainTaken, got, err)
	got, err = c.SetMailboxPassword(ctx, a.ID, MailboxPasswordInput{a.Revision, "info", "password1234"}, "test operator")
	refused(ErrMailboxPasswordWeak, got, err)
	if _, err = c.SetMailboxPassword(ctx, a.ID, MailboxPasswordInput{a.Revision, "info", testMailPassword2}, "test operator"); err != nil || f.named("info").password != testMailPassword2 {
		t.Fatal(err)
	}
	if e, err = c.SetMailboxQuota(ctx, a.ID, MailboxQuotaInput{a.Revision, "info", 60}, "test operator"); err != nil || f.named("info").quota != 60<<20 {
		t.Fatal(e, err)
	}
	if e, err = c.SetEmailAllowance(ctx, a.ID, EmailAllowanceInput{a.Revision, 160}, "test operator"); err != nil || e.AllowanceMB != 160 {
		t.Fatal(e, err)
	}
	if e, err = c.DeleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "sales"}, "test operator"); err != nil || len(e.Mailboxes) != 1 {
		t.Fatal(e, err)
	}
	e, err = c.DisableEmail(ctx, a.ID, DisableEmailInput{a.Revision, a.Domain}, "test operator")
	if err != nil || e.Hosted || len(f.domains) != 0 || len(f.accounts) != 0 || len(f.keys) != 0 {
		t.Fatalf("%+v %v", e, err)
	}
	if _, ok, err := s.emailAllowance(a.ID); ok || err != nil {
		t.Fatal("the allowance outlived the domain", err)
	}
	want := []string{"enabled", "mailbox_created info", "mailbox_created sales", "mailbox_password info", "refused info", "mailbox_password info", "mailbox_quota info", "allowance", "mailbox_deleted sales", "disabled"}
	if got := emailActionsOf(t, s, a.ID); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	// No password is in the journal or in any answer.
	journal := ""
	s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(emailBucket).ForEach(func(_, v []byte) error { journal += string(v); return nil })
	})
	for _, secret := range []string{testMailPassword, testMailPassword2, "password1234", testStalwartKey, "Stalwart's own"} {
		if strings.Contains(journal, secret) || strings.Contains(answers.String(), secret) {
			t.Fatal("a secret or Stalwart's text was kept or answered")
		}
	}
}

func TestEmailRoutesTakeOnlyTheirForm(t *testing.T) {
	s, f, a := emailTestStore(t)
	base := "/v1/accounts/" + a.ID + "/email"
	for name, request := range map[string]struct{ method, path, body string }{
		"a domain in the input": {"POST", base + "/enable", `{"input":{"expected_revision":1,"allowance_mb":100,"domain":"other.test"},"actor":"x"}`},
		"no actor":              {"POST", base + "/enable", `{"input":{"expected_revision":1,"allowance_mb":100}}`},
		"a bad id":              {"POST", "/v1/accounts/nope/email/enable", `{"input":{"expected_revision":1,"allowance_mb":100},"actor":"x"}`},
		"a read by POST":        {"POST", base, `{}`},
		"a change by GET":       {"GET", base + "/enable", ""},
		"no revision":           {"POST", base + "/mailbox-delete", `{"input":{"expected_version":"` + anyVersion + `","name":"info"},"actor":"x"}`},
		"no version":            {"POST", base + "/mailbox-delete", `{"input":{"expected_revision":1,"name":"info"},"actor":"x"}`},
		"a small allowance":     {"POST", base + "/enable", `{"input":{"expected_revision":1,"allowance_mb":1},"actor":"x"}`},
		"a plus in a name":      {"POST", base + "/mailbox-create", `{"input":{"expected_revision":1,"name":"a+b","password":"Correct-horse-77-staple","quota_mb":50},"actor":"x"}`},
		// Stalwart would store these as they are, as another password's hash.
		"a $ hash for a password":  {"POST", base + "/mailbox-create", `{"input":{"expected_revision":1,"name":"info","password":"$1$saltsalt$qjXMvbEw8oaL.CzflDtaK/","quota_mb":50},"actor":"x"}`},
		"a {} hash for a password": {"POST", base + "/mailbox-password", `{"input":{"expected_revision":1,"name":"info","password":"{SHA}W6ph5Mm5Pz8GgiULbPgzG37mj9g="},"actor":"x"}`},
	} {
		r := httptest.NewRequest(request.method, "http://unix"+request.path, strings.NewReader(request.body))
		r.Host = "unix"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler(s).ServeHTTP(w, r)
		if w.Code != 400 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if len(f.calls) != 0 {
		t.Fatal(f.calls)
	}
}

func TestEmailEnableRefusals(t *testing.T) {
	ctx := context.Background()
	// Another account's alias.
	s, f, a := emailTestStore(t)
	other, err := s.create(ctx, CreateInput{Username: "otheracct", Domain: "other.test", Reason: "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	records, err := s.records()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if r.Account.ID == other.ID {
			r.Domains = encodeSiteDomains(SiteDomains{Aliases: []string{a.Domain}, Redirects: []SiteRedirect{}})
			if _, ok := decodeSiteDomains(r.Domains); !ok {
				t.Fatal("the fixture's alias set does not decode")
			}
			if err = s.save(r); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err = s.enableEmail(ctx, a.ID, EnableEmailInput{a.Revision, 100}, "test operator"); err != ErrEmailDomainTaken || len(f.calls) != 0 {
		t.Fatal(err, f.calls)
	}

	// A domain Stalwart has already.
	s, f, a = emailTestStore(t)
	f.addDomain(a.Domain)
	if _, err = s.enableEmail(ctx, a.ID, EnableEmailInput{a.Revision, 100}, "test operator"); err != ErrEmailDomainTaken || len(emailActionsOf(t, s, a.ID)) != 0 {
		t.Fatal(err)
	}

	// The installer's own domain, with the broker's service account in it.
	s, _, _ = setupStore(t)
	p, f := stalwartFixture(t)
	s.mail = p
	a, err = s.create(ctx, CreateInput{Username: "panelacct", Domain: emailPanelDomain, Reason: "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	f.add(fakeMailObject{name: "sifruno-broker", kind: "User", domain: f.addDomain(emailPanelDomain), quota: 50 << 20})
	if _, err = s.enableEmail(ctx, a.ID, EnableEmailInput{a.Revision, 100}, "test operator"); err != ErrEmailDomainTaken {
		t.Fatal(err)
	}
	if e, err := s.email(ctx, a.ID); err != nil || e.Hosted || len(e.Mailboxes) != 0 {
		t.Fatal(e, err)
	}
	if _, err = s.disableEmail(ctx, a.ID, DisableEmailInput{a.Revision, emailPanelDomain}, "test operator"); err != ErrEmailNotHosted {
		t.Fatal(err)
	}
	if _, err = s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, anyVersion, "sifruno-broker"}, "test operator"); err != ErrEmailNotHosted || len(f.accounts) != 1 {
		t.Fatal(err)
	}
}

// A suspended account gets nothing more; what it has may still be removed.
func TestEmailOfASuspendedAccount(t *testing.T) {
	ctx := context.Background()
	s, _, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	createBox(t, s, a, "sales", 50)
	a, err := s.setState(ctx, a.ID, StateInput{"suspended", a.Revision, "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	for name, do := range map[string]func() (EmailDomain, error){
		"allowance": func() (EmailDomain, error) {
			return s.setEmailAllowance(ctx, a.ID, EmailAllowanceInput{a.Revision, 300}, "test operator")
		},
		"create": func() (EmailDomain, error) {
			return s.createMailbox(ctx, a.ID, CreateMailboxInput{a.Revision, "more", testMailPassword, 50}, "test operator")
		},
		"password": func() (EmailDomain, error) {
			return s.setMailboxPassword(ctx, a.ID, MailboxPasswordInput{a.Revision, "info", testMailPassword2}, "test operator")
		},
		"quota": func() (EmailDomain, error) {
			return s.setMailboxQuota(ctx, a.ID, MailboxQuotaInput{a.Revision, "info", 60}, "test operator")
		},
	} {
		if _, err := do(); !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "sales"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.disableEmail(ctx, a.ID, DisableEmailInput{a.Revision, a.Domain}, "test operator"); err != nil {
		t.Fatal(err)
	}
}

func TestEmailJournalsBeforeStalwartAndAfterAFailure(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	var during []string
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		if method != "x:Account/set" {
			return "", nil, false
		}
		during = emailActionsOf(t, s, a.ID)
		return method, map[string]any{"notDestroyed": map[string]any{f.named("info").id: map[string]any{"type": "forbidden", "description": "a text of Stalwart's own"}}}, true
	}
	_, err := s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "info"}, "test operator")
	if err != ErrUnavailable {
		t.Fatal(err)
	}
	if during[len(during)-1] != "mailbox_deleted info" {
		t.Fatal("not journaled before Stalwart was asked", during)
	}
	if got := emailActionsOf(t, s, a.ID); got[len(got)-1] != "failed info" {
		t.Fatal(got)
	}
}

// An id of another domain is never changed, whatever Stalwart's query says:
// here it ignores the filter and answers with another domain's object.
func TestEmailRefusesAnotherDomainsObjects(t *testing.T) {
	ctx := context.Background()
	for _, object := range []string{"x:Account", "x:DkimSignature"} {
		s, f, a := emailTestStore(t)
		enableEmailFixture(t, s, a, 200)
		foreign := f.addDomain("foreign.test")
		f.add(fakeMailObject{name: "boss", kind: "User", domain: foreign, quota: 50 << 20})
		f.hook = func(method string, args map[string]any) (string, any, bool) {
			if method == object+"/query" {
				args["filter"].(map[string]any)["domainId"] = foreign
			}
			return "", nil, false
		}
		keys := len(f.keys)
		if _, err := s.disableEmail(ctx, a.ID, DisableEmailInput{a.Revision, a.Domain}, "test operator"); err != ErrUnavailable {
			t.Fatal(object, err)
		}
		if f.named("boss") == nil || len(f.domains) != 2 || len(f.keys) != keys {
			t.Fatal(object, "another domain's object was removed")
		}
	}
}

// What was made by hand in the domain does not break a read, is not listed
// or changed one by one, and goes with the domain.
func TestEmailAccountsThePanelDidNotMake(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	d := f.domainID(a.Domain)
	f.add(fakeMailObject{name: "team", kind: "Group", domain: d})
	f.add(fakeMailObject{name: "unlimited", kind: "User", domain: d})
	f.add(fakeMailObject{name: "Odd+name", kind: "User", domain: d, quota: 1 << 40})
	e, err := s.email(ctx, a.ID)
	if err != nil || len(e.Mailboxes) != 1 {
		t.Fatal(e, err)
	}
	if _, err = checkedEmail(e, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "unlimited"}, "test operator"); err != ErrMailboxNotFound {
		t.Fatal(err)
	}
	if _, err = s.createMailbox(ctx, a.ID, CreateMailboxInput{a.Revision, "team", testMailPassword, 50}, "test operator"); err != ErrMailboxTaken {
		t.Fatal(err)
	}
	if _, err = s.disableEmail(ctx, a.ID, DisableEmailInput{a.Revision, a.Domain}, "test operator"); err != nil || len(f.accounts) != 0 {
		t.Fatal(err, len(f.accounts))
	}
}

func TestEmailMailboxLimit(t *testing.T) {
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, maxEmailAllowanceMB)
	for n := range maxMailboxes {
		f.add(fakeMailObject{name: "box" + string(rune('a'+n/26)) + string(rune('a'+n%26)), kind: "User", domain: f.domainID(a.Domain), quota: 50 << 20})
	}
	if _, err := s.createMailbox(context.Background(), a.ID, CreateMailboxInput{a.Revision, "more", testMailPassword, 50}, "test operator"); err != ErrMailboxLimit {
		t.Fatal(err)
	}
}

// A hosted domain without its allowance record has no room until one is set.
func TestEmailWithoutAnAllowanceRecord(t *testing.T) {
	ctx := context.Background()
	s, _, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 500)
	createBox(t, s, a, "info", 100)
	if err := s.removeEmailAllowance(a.ID); err != nil {
		t.Fatal(err)
	}
	e, err := s.email(ctx, a.ID)
	if err != nil || e.AllowanceMB != 100 {
		t.Fatal(e, err)
	}
	if _, err = s.createMailbox(ctx, a.ID, CreateMailboxInput{a.Revision, "more", testMailPassword, 50}, "test operator"); err != ErrEmailAllowance {
		t.Fatal(err)
	}
	if _, err = s.setMailboxQuota(ctx, a.ID, MailboxQuotaInput{a.Revision, "info", 101}, "test operator"); err != ErrEmailAllowance {
		t.Fatal(err)
	}
	if e, err = s.setEmailAllowance(ctx, a.ID, EmailAllowanceInput{a.Revision, 500}, "test operator"); err != nil || e.AllowanceMB != 500 {
		t.Fatal(e, err)
	}
}

func TestEmailDisableRepeatFinishesAHalfOne(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		if method == "x:Domain/set" {
			return "error", map[string]any{"type": "serverFail"}, true
		}
		return "", nil, false
	}
	in := DisableEmailInput{a.Revision, a.Domain}
	if _, err := s.disableEmail(ctx, a.ID, in, "test operator"); err != ErrUnavailable || len(f.domains) != 1 || len(f.accounts) != 0 {
		t.Fatal(err)
	}
	if _, ok, _ := s.emailAllowance(a.ID); !ok {
		t.Fatal("the allowance went before the domain")
	}
	// An answer that says destroyed while the domain stays is not success.
	f.hook = func(method string, args map[string]any) (string, any, bool) {
		if method == "x:Domain/set" {
			return method, map[string]any{"destroyed": args["destroy"]}, true
		}
		return "", nil, false
	}
	if _, err := s.disableEmail(ctx, a.ID, in, "test operator"); err != ErrUnavailable {
		t.Fatal(err)
	}
	f.hook = nil
	if e, err := s.disableEmail(ctx, a.ID, in, "test operator"); err != nil || e.Hosted || len(f.domains) != 0 {
		t.Fatal(e, err)
	}
}

func TestEmailOffAndSilent(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	f.down = true
	if e, err := s.email(ctx, a.ID); err != nil || !e.Unanswered || !e.Available || e.Hosted {
		t.Fatal(e, err)
	}
	f.down = false
	enableEmailFixture(t, s, a, 100)
	f.down = true
	if _, err := s.email(ctx, a.ID); err != ErrUnavailable {
		t.Fatal(err)
	}
	f.down = false
	if err := os.Remove(filepath.Join(s.mail.(*stalwartJMAP).dir, "api.key")); err != nil {
		t.Fatal(err)
	}
	e, err := s.email(ctx, a.ID)
	if err != nil || e.Available || e.Hosted || len(e.Recent) != 1 {
		t.Fatal(e, err)
	}
	if _, err = checkedEmail(e, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.createMailbox(ctx, a.ID, CreateMailboxInput{a.Revision, "info", testMailPassword, 50}, "test operator"); err != ErrEmailOff {
		t.Fatal(err)
	}
}

// The keys a new domain has not got yet are waited for, not for ever.
func TestEmailEnableWaitsForTheKeys(t *testing.T) {
	s, f, a := emailTestStore(t)
	f.newKeys = 0
	wait, poll := emailKeyWait, emailKeyPoll
	emailKeyWait, emailKeyPoll = time.Second, 10*time.Millisecond
	t.Cleanup(func() { emailKeyWait, emailKeyPoll = wait, poll })
	gets := 0
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		if method == "x:Domain/get" {
			if gets++; gets == 3 {
				f.newKeys = 2
			}
		}
		return "", nil, false
	}
	if e := enableEmailFixture(t, s, a, 100); len(e.Records) != 5 {
		b, _ := json.Marshal(e.Records)
		t.Fatal(string(b))
	}
}

// An account whose mail domain Stalwart has stays; one that never had email
// goes even while Stalwart is silent.
func TestEmailDeleteGate(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	in := func(a Account) DeleteInput {
		return DeleteInput{ExpectedRevision: a.Revision, Reason: "Synthetic verification"}
	}
	f.down = true
	if _, err := s.delete(ctx, a.ID, in(a), "test operator"); err != nil {
		t.Fatal("never had email: ", err)
	}

	s, f, a = emailTestStore(t)
	enableEmailFixture(t, s, a, 100)
	if _, err := s.delete(ctx, a.ID, in(a), "test operator"); err != ErrEmailHosted {
		t.Fatal(err)
	}
	f.down = true
	if _, err := s.delete(ctx, a.ID, in(a), "test operator"); err != ErrEmailUnchecked || !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	f.down = false
	if _, err := s.disableEmail(ctx, a.ID, DisableEmailInput{a.Revision, a.Domain}, "test operator"); err != nil {
		t.Fatal(err)
	}
	// Turned off, but Stalwart does not say so: still not guessed.
	f.down = true
	if _, err := s.delete(ctx, a.ID, in(a), "test operator"); err != ErrEmailUnchecked {
		t.Fatal(err)
	}
	f.down = false
	if _, err := s.delete(ctx, a.ID, in(a), "test operator"); err != nil {
		t.Fatal(err)
	}
}

func TestEmailFollowsSuspendAndResume(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	d := f.domainID(a.Domain)
	f.add(fakeMailObject{name: "unlimited", kind: "User", domain: d})
	f.add(fakeMailObject{name: "team", kind: "Group", domain: d})
	other := f.add(fakeMailObject{name: "info", kind: "User", domain: f.addDomain("foreign.test"), quota: 50 << 20})
	suspended := func() []string {
		var names []string
		for _, b := range f.accounts {
			if b.suspended {
				names = append(names, b.name)
			}
		}
		return names
	}
	set := func(state string, pending bool) {
		t.Helper()
		accounts, err := s.list(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.setState(ctx, a.ID, StateInput{state, accounts[0].Revision, "Synthetic"}, "test operator")
		if err != nil || got.State != state || got.MailboxesPending != pending {
			t.Fatalf("%+v %v", got, err)
		}
	}
	stored := func() string {
		accounts, err := s.list(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return accounts[0].State
	}
	// Stalwart silent: the account is suspended, and the answer says that
	// its mailboxes are not.
	f.down = true
	set("suspended", true)
	if stored() != "suspended" || len(suspended()) != 0 {
		t.Fatal(stored(), suspended())
	}
	if got := emailActionsOf(t, s, a.ID); got[len(got)-1] != "failed" {
		t.Fatal(got)
	}
	f.down = false
	// The same suspend again repeats the step.
	if set("suspended", false); !slices.Equal(suspended(), []string{"info", "unlimited"}) || other.suspended {
		t.Fatal(suspended())
	}
	// A resume that Stalwart refuses says so; again, it restores them.
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		if method == "x:Account/set" {
			return method, map[string]any{"notUpdated": map[string]any{"x": map[string]any{"type": "forbidden"}}}, true
		}
		return "", nil, false
	}
	if set("active", true); stored() != "active" || len(suspended()) != 2 {
		t.Fatal(stored(), suspended())
	}
	f.hook = nil
	if set("active", false); len(suspended()) != 0 {
		t.Fatal(suspended())
	}
}

func TestEmailSuspendOfAnAccountThatNeverHadIt(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	f.down = true
	a, err := s.setState(ctx, a.ID, StateInput{"suspended", a.Revision, "Synthetic"}, "test operator")
	if err != nil || a.State != "suspended" {
		t.Fatal(a, err)
	}
	if a, err = s.setState(ctx, a.ID, StateInput{"active", a.Revision, "Synthetic"}, "test operator"); err != nil || a.State != "active" {
		t.Fatal(a, err)
	}
	if len(emailActionsOf(t, s, a.ID)) != 0 {
		t.Fatal("a row for an account without email")
	}
}

// A website suspended while Stalwart is stopped may not go on sending once
// it is back, also when the broker stopped before its mailboxes followed.
func TestEmailFollowerPutsMailboxesRight(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	log := captureRecoveryLog(t)
	follower := newEmailFollower()
	s.emailWake = follower.wake
	if !follower.follow(ctx, s) {
		t.Fatal("nothing to put right was not right")
	}
	f.down = true
	if got, err := s.setState(ctx, a.ID, StateInput{"suspended", a.Revision, "Synthetic"}, "test operator"); err != nil || !got.MailboxesPending {
		t.Fatal(got, err)
	}
	select {
	case <-follower.wakeup:
	default:
		t.Fatal("the follower was not asked to look")
	}
	rows := len(emailActionsOf(t, s, a.ID))
	for range 3 {
		if follower.follow(ctx, s) || f.named("info").suspended {
			t.Fatal("done with Stalwart stopped")
		}
	}
	if got := strings.Count(log.String(), "tried again every minute"); got != 1 || len(emailActionsOf(t, s, a.ID)) != rows {
		t.Fatalf("%d log lines, %d rows after %d: %s", got, len(emailActionsOf(t, s, a.ID)), rows, log.String())
	}
	f.down = false
	if !follower.follow(ctx, s) || !f.named("info").suspended || !strings.Contains(log.String(), "match their accounts again") {
		t.Fatal("not put right: ", log.String())
	}
	// What is right already is only read.
	f.calls = nil
	if !follower.follow(ctx, s) || slices.Contains(f.calls, "x:Account/set") {
		t.Fatal(f.calls)
	}
	// A broker started again finds an active account's locked mailbox.
	accounts, err := s.list(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.setAccountState(ctx, a.ID, StateInput{"active", accounts[0].Revision, "Synthetic"}, "test operator"); err != nil || !f.named("info").suspended {
		t.Fatal(err)
	}
	running, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); newEmailFollower().run(running, s) }()
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		f.mu.Lock()
		locked := f.named("info").suspended
		f.mu.Unlock()
		if !locked {
			break
		}
		if time.Now().After(until) {
			t.Fatal("the mailbox stayed locked")
		}
	}
	stop()
	<-done
}

// One website whose mailboxes cannot be changed keeps no other suspended
// website's open.
func TestEmailFollowerGoesOnPastAFailure(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	b, err := s.create(ctx, CreateInput{Username: "otheracct", Domain: "other.test", Reason: "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	captureRecoveryLog(t)
	for _, x := range []Account{a, b} {
		enableEmailFixture(t, s, x, 100)
		createBox(t, s, x, "info", 50)
		if _, err = s.setAccountState(ctx, x.ID, StateInput{"suspended", x.Revision, "Synthetic"}, "test operator"); err != nil {
			t.Fatal(err)
		}
	}
	// Whichever comes first is refused, and only that one.
	refused := ""
	f.hook = func(method string, args map[string]any) (string, any, bool) {
		if method != "x:Account/set" {
			return "", nil, false
		}
		for id := range args["update"].(map[string]any) {
			if refused == "" {
				refused = id
			}
			if id == refused {
				return method, map[string]any{"notUpdated": map[string]any{id: map[string]any{"type": "forbidden"}}}, true
			}
		}
		return "", nil, false
	}
	if newEmailFollower().follow(ctx, s) {
		t.Fatal("done with one refused")
	}
	for _, box := range f.accounts {
		if box.suspended == (box.id == refused) {
			t.Fatalf("%s of %s: suspended %v", box.name, f.domains[box.domain], box.suspended)
		}
	}
}

// A suspend that ends in recovery stops the mailboxes all the same.
func TestEmailFollowsASuspendInRecovery(t *testing.T) {
	ctx := context.Background()
	s, native, _ := setupStore(t)
	p, f := stalwartFixture(t)
	s.mail = p
	a := createFixture(t, s)
	enableEmailFixture(t, s, a, 100)
	createBox(t, s, a, "info", 50)
	captureRecoveryLog(t)
	native.failure = "state-after"
	if _, err := s.setState(ctx, a.ID, StateInput{"suspended", a.Revision, "Synthetic"}, "test operator"); err != ErrRecovery {
		t.Fatal(err)
	}
	if !f.named("info").suspended {
		t.Fatal("the mailbox is still open")
	}
}

// Email turned off is as good as never on: a suspend does not wait for a
// Stalwart that is stopped, and writes nothing.
func TestEmailSuspendAfterEmailWasTurnedOff(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 100)
	if _, err := s.disableEmail(ctx, a.ID, DisableEmailInput{a.Revision, a.Domain}, "test operator"); err != nil {
		t.Fatal(err)
	}
	f.down = true
	got, err := s.setState(ctx, a.ID, StateInput{"suspended", a.Revision, "Synthetic"}, "test operator")
	if err != nil || got.MailboxesPending {
		t.Fatal(got, err)
	}
	if rows := emailActionsOf(t, s, a.ID); rows[len(rows)-1] != "disabled" {
		t.Fatal(rows)
	}
	if e, err := s.email(ctx, a.ID); err != nil || e.Hosted || !e.Unanswered {
		t.Fatal(e, err)
	}
}

// What Stalwart refused changed nothing, and the journal says so.
func TestEmailJournalSaysWhatWasRefused(t *testing.T) {
	ctx := context.Background()
	s, _, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 100)
	if _, err := s.createMailbox(ctx, a.ID, CreateMailboxInput{a.Revision, "info", "password1234", 50}, "test operator"); err != ErrMailboxPasswordWeak {
		t.Fatal(err)
	}
	if rows := emailActionsOf(t, s, a.ID); !slices.Equal(rows[len(rows)-2:], []string{"mailbox_created info", "refused info"}) {
		t.Fatal(rows)
	}
}

// countingMail counts the reads that ask Stalwart at the same time.
type countingMail struct {
	mailSystem
	now, most atomic.Int32
}

func (c *countingMail) Accounts(ctx context.Context, domainID string) ([]stalwartAccount, error) {
	n := c.now.Add(1)
	defer c.now.Add(-1)
	for {
		most := c.most.Load()
		if n <= most || c.most.CompareAndSwap(most, n) {
			break
		}
	}
	time.Sleep(5 * time.Millisecond)
	return c.mailSystem.Accounts(ctx, domainID)
}

// Stalwart refuses a fifth request at once, so reads leave room for a
// suspend however many there are.
func TestEmailReadsLeaveRoomForChanges(t *testing.T) {
	ctx := context.Background()
	s, _, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 100)
	counting := &countingMail{mailSystem: s.mail}
	s.mail = counting
	var reads sync.WaitGroup
	for range 20 {
		reads.Go(func() {
			if _, err := s.email(ctx, a.ID); err != nil {
				t.Error(err)
			}
		})
	}
	reads.Wait()
	if most := counting.most.Load(); most != maxEmailReads {
		t.Fatalf("%d reads at once", most)
	}
	// One that gives up while it waits holds nothing.
	for range maxEmailReads {
		s.emailReads <- struct{}{}
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.email(gone, a.ID); err != ErrUnavailable {
		t.Fatal(err)
	}
}

func TestEmailOffByJournal(t *testing.T) {
	rows := func(first uint64, actions ...string) []EmailEvent {
		var out []EmailEvent
		for i, a := range actions {
			out = append(out, EmailEvent{Sequence: first + uint64(i), Action: a})
		}
		return out
	}
	for name, c := range map[string]struct {
		events []EmailEvent
		off    bool
	}{
		"never on":                      {nil, true},
		"on":                            {rows(1, "enabled"), false},
		"turned off":                    {rows(1, "enabled", "disabled"), true},
		"turning off was unconfirmed":   {rows(1, "enabled", "disabled", "failed"), false},
		"turning on was unconfirmed":    {rows(1, "enabled", "failed"), false},
		"turning on was refused":        {rows(1, "enabled", "refused", "enabled", "refused"), true},
		"refused after it was off":      {rows(1, "enabled", "disabled", "enabled", "refused"), true},
		"a mailbox was refused":         {rows(1, "enabled", "mailbox_created", "refused"), false},
		"only refusals of a longer one": {rows(51, "mailbox_created", "refused"), false},
	} {
		if got := emailOffByJournal(c.events); got != c.off {
			t.Errorf("%s: off %v", name, got)
		}
	}
}
