//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const elsewhere = "anna@else.test"

func setForward(t *testing.T, s *store, a Account, name string, to ...string) {
	t.Helper()
	if _, err := s.setForwarder(context.Background(), a.ID, ForwarderInput{a.Revision, name, true, to}, "test operator"); err != nil {
		t.Fatal(name, err)
	}
}

// The panel's client against the broker's routes and a Stalwart, over the
// forwarders and the catch-all of one account.
func TestForwardersThroughTheRoutes(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	h := handler(s)
	c := &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})}}
	const actor = "test operator"
	set := func(name string, fresh bool, to ...string) (EmailDomain, error) {
		return c.SetForwarder(ctx, a.ID, ForwarderInput{a.Revision, name, fresh, to}, actor)
	}
	refused := func(want error, _ EmailDomain, err error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Errorf("want %v, got %v", want, err)
		}
	}
	e, err := set("sales", true, elsewhere)
	refused(ErrEmailNotHosted, e, err)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	f.addDomain("neighbour.test")
	f.add(fakeMailObject{name: "bob", kind: "User", domain: f.domainID("neighbour.test"), quota: 50 << 20})

	e, err = set("sales", true, "info@fixture.test", elsewhere)
	if err != nil || len(e.Forwarders) != 1 || e.Forwarders[0].Name != "sales" || !slices.Equal(e.Forwarders[0].To, []string{elsewhere, "info@fixture.test"}) {
		t.Fatalf("%+v %v", e, err)
	}
	// A name is a mailbox's or a forwarder's, and the refusal says which.
	e, err = set("sales", true, "other@else.test")
	refused(ErrForwarderTaken, e, err)
	e, err = set("info", true, elsewhere)
	refused(ErrMailboxTaken, e, err)
	e, err = c.CreateMailbox(ctx, a.ID, CreateMailboxInput{a.Revision, "sales", testMailPassword, 50}, actor)
	refused(ErrForwarderTaken, e, err)
	e, err = set("nobody", false, elsewhere)
	refused(ErrForwarderNotFound, e, err)
	// An address hosted here must be there, on this website or another.
	e, err = set("more", true, "inof@fixture.test")
	refused(ErrForwardTo, e, err)
	e, err = set("more", true, elsewhere, "bobb@neighbour.test")
	refused(ErrForwardTo, e, err)
	e, err = set("more", true, "more@fixture.test")
	refused(ErrInvalid, e, err)
	e, err = set("more", true, elsewhere, "more+x@fixture.test")
	refused(ErrInvalid, e, err)
	if got := f.forwards(); got != "sales>anna@else.test,info@fixture.test" {
		t.Fatal(got)
	}
	if e, err = set("sales", false, "bob@neighbour.test", "info+sales@fixture.test"); err != nil || f.forwards() != "sales>bob@neighbour.test,info+sales@fixture.test" {
		t.Fatal(e, err, f.forwards())
	}
	if _, err = set("team", true, "sales@fixture.test"); err != nil {
		t.Fatal("a forwarder may lead to another", err)
	}

	catch := func(name string) (EmailDomain, error) {
		return c.SetCatchAll(ctx, a.ID, CatchAllInput{a.Revision, name}, actor)
	}
	e, err = catch("sales")
	refused(ErrMailboxNotFound, e, err)
	if e, err = catch("info"); err != nil || e.CatchAll != "info@fixture.test" || f.catchAll[f.domainID(a.Domain)] != "info@fixture.test" {
		t.Fatal(e, err)
	}
	if e, err = catch(""); err != nil || e.CatchAll != "" || f.catchAll[f.domainID(a.Domain)] != "" {
		t.Fatal(e, err)
	}
	e, err = c.DeleteForwarder(ctx, a.ID, DeleteForwarderInput{a.Revision, "info"}, actor)
	refused(ErrForwarderNotFound, e, err)
	if e, err = c.DeleteForwarder(ctx, a.ID, DeleteForwarderInput{a.Revision, "team"}, actor); err != nil || len(e.Forwarders) != 1 {
		t.Fatal(e, err)
	}
	want := []string{"mailbox_created info", "forwarder_created sales", "mailbox_created sales", "refused sales", "forwarder_changed sales", "forwarder_created team", "catch_all_set info", "catch_all_off", "forwarder_deleted team"}
	if got := emailActionsOf(t, s, a.ID); !slices.Equal(got[1:], want) {
		t.Fatal(got)
	}
}

func TestForwarderRoutesTakeOnlyTheirForm(t *testing.T) {
	s, f, a := emailTestStore(t)
	base := "/v1/accounts/" + a.ID + "/email"
	set := func(to string) string {
		return `{"input":{"expected_revision":1,"name":"sales","new":true,"to":` + to + `},"actor":"x"}`
	}
	many := make([]string, maxForwardTo+1)
	for i := range many {
		many[i] = fmt.Sprintf(`"a%d@else.test"`, i)
	}
	for name, request := range map[string]struct{ path, body string }{
		"no address":                {"/forwarder-set", set(`[]`)},
		"null":                      {"/forwarder-set", set(`null`)},
		"one that is no list":       {"/forwarder-set", set(`"anna@else.test"`)},
		"eleven":                    {"/forwarder-set", set("[" + strings.Join(many, ",") + "]")},
		"one twice":                 {"/forwarder-set", set(`["anna@else.test","anna@else.test"]`)},
		"capitals":                  {"/forwarder-set", set(`["Anna@else.test"]`)},
		"the panel's own domain":    {"/forwarder-set", set(`["sifruno-broker@panel.sifruno.internal"]`)},
		"no domain":                 {"/forwarder-set", set(`["anna"]`)},
		"a host":                    {"/forwarder-set", set(`["anna@localhost"]`)},
		"an address literal":        {"/forwarder-set", set(`["anna@[192.0.2.1]"]`)},
		"a quoted name":             {"/forwarder-set", set(`["\"anna b\"@else.test"]`)},
		"a letter outside ASCII":    {"/forwarder-set", set(`["änna@else.test"]`)},
		"a domain outside ASCII":    {"/forwarder-set", set(`["anna@ëlse.test"]`)},
		"a display name":            {"/forwarder-set", set(`["Anna <anna@else.test>"]`)},
		"a line break":              {"/forwarder-set", set(`["anna@else.test\r\nRCPT TO:<x@y.test>"]`)},
		"two dots":                  {"/forwarder-set", set(`["an..na@else.test"]`)},
		"a long name":               {"/forwarder-set", set(`["` + strings.Repeat("a", 65) + `@else.test"]`)},
		"a domain in the input":     {"/forwarder-set", `{"input":{"expected_revision":1,"name":"sales","domain":"other.test","to":["anna@else.test"]},"actor":"x"}`},
		"a plus in the name":        {"/forwarder-set", `{"input":{"expected_revision":1,"name":"a+b","new":true,"to":["anna@else.test"]},"actor":"x"}`},
		"a delete with no name":     {"/forwarder-delete", `{"input":{"expected_revision":1},"actor":"x"}`},
		"a catch-all elsewhere":     {"/catch-all", `{"input":{"expected_revision":1,"name":"anna@else.test"},"actor":"x"}`},
		"a catch-all and no person": {"/catch-all", `{"input":{"expected_revision":1,"name":"info"}}`},
	} {
		r := httptest.NewRequest("POST", "http://unix"+base+request.path, strings.NewReader(request.body))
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
	for _, good := range []string{"anna@else.test", "a.b-c_d+tag@mail.else.test", "o'neil@else.test", "a@xn--bcher-kva.test", strings.Repeat("a", 64) + "@else.test"} {
		if !validForwardAddress(good) {
			t.Error(good)
		}
	}
}

// Stalwart takes mail for a mailbox that is gone and loses it when a
// forwarder or the catch-all leads there, so nothing does when it goes.
func TestDeletingAMailboxDetachesItFirst(t *testing.T) {
	ctx := context.Background()
	fixture := func(t *testing.T) (*store, *fakeStalwart, Account) {
		s, f, a := emailTestStore(t)
		enableEmailFixture(t, s, a, 200)
		createBox(t, s, a, "info", 50)
		createBox(t, s, a, "anna", 50)
		setForward(t, s, a, "both", "info@fixture.test", "info+b@fixture.test", elsewhere)
		setForward(t, s, a, "only", "info@fixture.test")
		setForward(t, s, a, "chain", "only@fixture.test")
		setForward(t, s, a, "annas", "anna@fixture.test")
		f.addList(f.domainID(a.Domain), "loop", "loop@fixture.test", "only@fixture.test")
		if _, err := s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, "info"}, "test operator"); err != nil {
			t.Fatal(err)
		}
		f.calls = nil
		return s, f, a
	}
	s, f, a := fixture(t)
	var order []string
	f.hook = func(method string, args map[string]any) (string, any, bool) {
		if strings.HasSuffix(method, "/set") {
			order = append(order, method+" "+f.forwards()+" "+f.catchAll[f.domainID(a.Domain)])
		}
		return "", nil, false
	}
	e, err := s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, "info"}, "test operator")
	if err != nil || e.CatchAll != "" || f.named("info") != nil {
		t.Fatalf("%+v %v", e, err)
	}
	// "loop" names itself as well, which only a list made by hand can: it
	// has another address left, so it stays, and leads nowhere in the end.
	if got := f.forwards(); got != "annas>anna@fixture.test both>anna@else.test loop>loop@fixture.test" {
		t.Fatal(got)
	}
	if last := order[len(order)-1]; last != "x:Account/set annas>anna@fixture.test both>anna@else.test loop>loop@fixture.test " {
		t.Fatal("the mailbox went while something led to it: ", order)
	}
	want := []string{"catch_all_off", "forwarder_changed both", "forwarder_changed loop", "forwarder_deleted chain", "forwarder_deleted only", "mailbox_deleted info"}
	if got := emailActionsOf(t, s, a.ID); !slices.Equal(got[len(got)-len(want):], want) {
		t.Fatal(got)
	}

	// Stalwart fails on the way: the mailbox stays.
	s, f, a = fixture(t)
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		return "error", map[string]any{"type": "serverFail"}, method == "x:MailingList/set"
	}
	if _, err = s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, "info"}, "test operator"); err != ErrUnavailable || f.named("info") == nil {
		t.Fatal(err)
	}
	if got := emailActionsOf(t, s, a.ID); !slices.Equal(got[len(got)-3:], []string{"catch_all_off", "forwarder_changed both", "failed both"}) {
		t.Fatal(got)
	}

	// The catch-all of another mailbox, and a forwarder that goes.
	s, f, a = fixture(t)
	if _, err = s.deleteForwarder(ctx, a.ID, DeleteForwarderInput{a.Revision, "only"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if got := f.forwards(); got != "annas>anna@fixture.test both>anna@else.test,info+b@fixture.test,info@fixture.test loop>loop@fixture.test" || f.catchAll[f.domainID(a.Domain)] != "info@fixture.test" {
		t.Fatal(got, f.catchAll)
	}
}

func TestEmailDisableRemovesForwardersFirst(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	setForward(t, s, a, "sales", "info@fixture.test")
	f.addList(f.domainID(a.Domain), "By+hand", elsewhere)
	neighbour := f.addDomain("neighbour.test")
	f.addList(neighbour, "sales", elsewhere)
	if _, err := s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, "info"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	// Only a forwarder is left in the domain: it still hosts email.
	if _, err := s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, "info"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	setForward(t, s, a, "sales", elsewhere)
	if _, err := s.delete(ctx, a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "Synthetic verification"}, "test operator"); err != ErrEmailHosted {
		t.Fatal(err)
	}
	createBox(t, s, a, "info", 50)
	if _, err := s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, "info"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	// Stopped before the accounts: nothing leads to one that is gone.
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		return "error", map[string]any{"type": "serverFail"}, method == "x:Account/set"
	}
	in := DisableEmailInput{a.Revision, a.Domain}
	if _, err := s.disableEmail(ctx, a.ID, in, "test operator"); err != ErrUnavailable || f.forwards() != "sales>anna@else.test" || f.catchAll[f.domainID(a.Domain)] != "" || f.named("info") == nil {
		t.Fatal(err, f.forwards(), f.catchAll)
	}
	f.hook = nil
	if e, err := s.disableEmail(ctx, a.ID, in, "test operator"); err != nil || e.Hosted {
		t.Fatal(e, err)
	}
	if len(f.lists) != 1 || f.lists[0].domain != neighbour {
		t.Fatal("another domain's forwarder went too", f.forwards())
	}
}

// A mail server set up by a release without forwarders: the mailboxes and
// the catch-all work as before, and the forwarders say what is wrong.
func TestEmailWithAnOlderSetup(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	f.oldRole = true
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	e, err := s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, "info"}, "test operator")
	if err != nil || !e.ForwardersOff || len(e.Mailboxes) != 1 || e.CatchAll != "info@fixture.test" {
		t.Fatal(e, err)
	}
	if _, err = checkedEmail(e, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, "sales", true, []string{elsewhere}}, "test operator"); err != ErrForwardersOff {
		t.Fatal(err)
	}
	if _, err = s.deleteForwarder(ctx, a.ID, DeleteForwarderInput{a.Revision, "sales"}, "test operator"); err != ErrForwardersOff {
		t.Fatal(err)
	}
	if e, err = s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, "info"}, "test operator"); err != nil || e.CatchAll != "" {
		t.Fatal(e, err)
	}
	if _, err = s.disableEmail(ctx, a.ID, DisableEmailInput{a.Revision, a.Domain}, "test operator"); err != nil {
		t.Fatal(err)
	}
}

func TestForwardersOfASuspendedAccount(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	setForward(t, s, a, "sales", elsewhere)
	if _, err := s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, "info"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	a, err := s.setState(ctx, a.ID, StateInput{"suspended", a.Revision, "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if f.forwards() != "sales>anna@else.test" || f.catchAll[f.domainID(a.Domain)] != "info@fixture.test" {
		t.Fatal("a suspend changed them", f.forwards(), f.catchAll)
	}
	if _, err = s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, "sales", false, []string{"x@else.test"}}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err = s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, "info"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err = s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, ""}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.deleteForwarder(ctx, a.ID, DeleteForwarderInput{a.Revision, "sales"}, "test operator"); err != nil {
		t.Fatal(err)
	}
}

func TestForwarderLimit(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	d := f.domainID(a.Domain)
	for n := range maxForwarders {
		f.addList(d, fmt.Sprintf("f%d", n), elsewhere)
	}
	f.addList(d, "By+hand", elsewhere)
	f.addList(d, "empty")
	e, err := s.email(ctx, a.ID)
	if err != nil || len(e.Forwarders) != maxForwarders {
		t.Fatal(len(e.Forwarders), err)
	}
	if _, err = checkedEmail(e, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, "more", true, []string{elsewhere}}, "test operator"); err != ErrForwarderLimit {
		t.Fatal(err)
	}
	if _, err = s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, "empty", true, []string{elsewhere}}, "test operator"); err != ErrForwarderTaken {
		t.Fatal(err)
	}
	if _, err = s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, "f1", false, []string{"x@else.test"}}, "test operator"); err != nil {
		t.Fatal(err)
	}
}

func TestClientRefusesForwardersTheBrokerWouldNotGive(t *testing.T) {
	s, _, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	setForward(t, s, a, "sales", elsewhere)
	for name, spoil := range map[string]func(e *EmailDomain){
		"none":                    func(e *EmailDomain) { e.Forwarders = nil },
		"no address":              func(e *EmailDomain) { e.Forwarders[0].To = nil },
		"a bad address":           func(e *EmailDomain) { e.Forwarders[0].To = []string{"<script>"} },
		"a mailbox's name":        func(e *EmailDomain) { e.Forwarders[0].Name = "info" },
		"a bad catch-all":         func(e *EmailDomain) { e.CatchAll = "info" },
		"forwarders that are off": func(e *EmailDomain) { e.ForwardersOff = true },
		"forwarders and no domain": func(e *EmailDomain) {
			e.Hosted, e.Mailboxes, e.Records, e.AllowanceMB = false, []Mailbox{}, []DNSRecordSet{}, 0
		},
	} {
		e, err := s.email(context.Background(), a.ID)
		if err != nil {
			t.Fatal(err)
		}
		spoil(&e)
		if _, err = checkedEmail(e, a.ID); err != ErrUnavailable {
			t.Errorf("%s: %v", name, err)
		}
	}
}
