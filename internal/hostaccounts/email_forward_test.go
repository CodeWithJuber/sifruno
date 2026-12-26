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
	if _, err := s.setForwarder(context.Background(), a.ID, ForwarderInput{a.Revision, "", name, true, to}, "test operator"); err != nil {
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
		version := ""
		if !fresh {
			version = seen(t, s, a)
		}
		return c.SetForwarder(ctx, a.ID, ForwarderInput{a.Revision, version, name, fresh, to}, actor)
	}
	refused := func(want error, _ EmailDomain, err error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Errorf("want %v, got %v", want, err)
		}
	}
	// The refusal of an address names it.
	address := func(want error, address string, _ EmailDomain, err error) {
		t.Helper()
		at := (*ForwardAddressError)(nil)
		if !errors.Is(err, want) || !errors.Is(err, ErrInvalid) || !errors.As(err, &at) || at.Address != address {
			t.Errorf("want %v for %s, got %#v", want, address, err)
		}
	}
	e, err := set("sales", true, elsewhere)
	refused(ErrEmailNotHosted, e, err)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	f.addDomain("neighbour.test")
	f.add(fakeMailObject{name: "bob", kind: "User", domain: f.domainID("neighbour.test"), quota: 50 << 20})
	f.addList(f.domainID("neighbour.test"), "team", "bob@neighbour.test", "later@fixture.test")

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
	address(ErrForwardTo, "inof@fixture.test", e, err)
	e, err = set("more", true, elsewhere, "bobb@neighbour.test")
	address(ErrForwardTo, "bobb@neighbour.test", e, err)
	e, err = set("more", true, elsewhere, "more+x@fixture.test")
	address(ErrForwardTo, "more+x@fixture.test", e, err)
	// A forwarder never leads to one. Another website's is refused as one
	// that is not there.
	e, err = set("more", true, elsewhere, "sales+x@fixture.test")
	address(ErrForwardToForwarder, "sales+x@fixture.test", e, err)
	e, err = set("sales", false, "sales@fixture.test")
	address(ErrForwardToForwarder, "sales@fixture.test", e, err)
	e, err = set("more", true, "team@neighbour.test")
	address(ErrForwardTo, "team@neighbour.test", e, err)
	// The refusal says whose forwarders lead there, but not in its text.
	e, err = set("later", true, elsewhere)
	refused(ErrForwarderNamed, e, err)
	if named := (*ForwarderNamedError)(nil); !errors.As(err, &named) || named.By == nil || !slices.Equal(named.By.Domains, []string{"neighbour.test"}) || named.By.More != 0 || strings.Contains(err.Error(), "neighbour") {
		t.Errorf("%#v", err)
	}
	// Stalwart does not know the ending.
	e, err = set("more", true, elsewhere, "bob@else.con")
	address(ErrForwardRefused, "bob@else.con", e, err)
	e, err = set("sales", false, "bob@else.con")
	address(ErrForwardRefused, "bob@else.con", e, err)
	const theirs = "team>bob@neighbour.test,later@fixture.test"
	if got := f.forwards(); got != "sales>anna@else.test,info@fixture.test "+theirs {
		t.Fatal(got)
	}
	if e, err = set("sales", false, "bob@neighbour.test", "info+sales@fixture.test"); err != nil || f.forwards() != "sales>bob@neighbour.test,info+sales@fixture.test "+theirs {
		t.Fatal(e, err, f.forwards())
	}

	catch := func(name string) (EmailDomain, error) {
		return c.SetCatchAll(ctx, a.ID, CatchAllInput{a.Revision, seen(t, s, a), name}, actor)
	}
	e, err = catch("sales")
	refused(ErrMailboxNotFound, e, err)
	if e, err = catch("info"); err != nil || e.CatchAll != "info@fixture.test" || f.catchAll[f.domainID(a.Domain)] != "info@fixture.test" {
		t.Fatal(e, err)
	}
	if e, err = catch(""); err != nil || e.CatchAll != "" || f.catchAll[f.domainID(a.Domain)] != "" {
		t.Fatal(e, err)
	}
	e, err = c.DeleteForwarder(ctx, a.ID, DeleteForwarderInput{a.Revision, seen(t, s, a), "info"}, actor)
	refused(ErrForwarderNotFound, e, err)
	if e, err = c.DeleteForwarder(ctx, a.ID, DeleteForwarderInput{a.Revision, seen(t, s, a), "sales"}, actor); err != nil || len(e.Forwarders) != 0 {
		t.Fatal(e, err)
	}
	want := []string{"refused sales", "forwarder_created more", "refused more", "forwarder_changed sales", "refused sales", "forwarder_changed sales", "catch_all_set info", "catch_all_off", "forwarder_deleted sales"}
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
		"a new one with a version":  {"/forwarder-set", `{"input":{"expected_revision":1,"expected_version":"` + anyVersion + `","name":"sales","new":true,"to":["anna@else.test"]},"actor":"x"}`},
		"a change without one":      {"/forwarder-set", `{"input":{"expected_revision":1,"name":"sales","new":false,"to":["anna@else.test"]},"actor":"x"}`},
		"a delete without one":      {"/forwarder-delete", `{"input":{"expected_revision":1,"name":"sales"},"actor":"x"}`},
		"a version of another form": {"/forwarder-delete", `{"input":{"expected_revision":1,"expected_version":"1","name":"sales"},"actor":"x"}`},
		"a delete with no name":     {"/forwarder-delete", `{"input":{"expected_revision":1,"expected_version":"` + anyVersion + `"},"actor":"x"}`},
		"a catch-all elsewhere":     {"/catch-all", `{"input":{"expected_revision":1,"expected_version":"` + anyVersion + `","name":"anna@else.test"},"actor":"x"}`},
		"a catch-all and no person": {"/catch-all", `{"input":{"expected_revision":1,"expected_version":"` + anyVersion + `","name":"info"}}`},
		"off without a version":     {"/catch-all", `{"input":{"expected_revision":1,"name":""},"actor":"x"}`},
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
// forwarder or the catch-all leads there, so nothing of the website's does
// when it goes.
func TestDeletingAMailboxDetachesItFirst(t *testing.T) {
	ctx := context.Background()
	fixture := func(t *testing.T) (*store, *fakeStalwart, Account) {
		s, f, a := emailTestStore(t)
		enableEmailFixture(t, s, a, 200)
		createBox(t, s, a, "info", 50)
		createBox(t, s, a, "anna", 50)
		setForward(t, s, a, "both", "info@fixture.test", "info+b@fixture.test", elsewhere)
		setForward(t, s, a, "only", "info@fixture.test")
		setForward(t, s, a, "annas", "anna@fixture.test")
		if _, err := s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, seen(t, s, a), "info"}, "test operator"); err != nil {
			t.Fatal(err)
		}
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
	e, err := s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "info"}, "test operator")
	if err != nil || e.CatchAll != "" || f.named("info") != nil || len(e.Missing) != 0 {
		t.Fatalf("%+v %v", e, err)
	}
	if last := order[len(order)-1]; last != "x:Account/set annas>anna@fixture.test both>anna@else.test " {
		t.Fatal("the mailbox went while something led to it: ", order)
	}
	want := []string{"catch_all_off", "forwarder_changed both", "forwarder_deleted only", "mailbox_deleted info"}
	if got := emailActionsOf(t, s, a.ID); !slices.Equal(got[len(got)-len(want):], want) {
		t.Fatal(got)
	}

	// Stalwart fails on the way: the mailbox stays.
	s, f, a = fixture(t)
	version := seen(t, s, a)
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		return "error", map[string]any{"type": "serverFail"}, method == "x:MailingList/set"
	}
	if _, err = s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, version, "info"}, "test operator"); err != ErrUnavailable || f.named("info") == nil {
		t.Fatal(err)
	}
	if got := emailActionsOf(t, s, a.ID); !slices.Equal(got[len(got)-3:], []string{"catch_all_off", "forwarder_changed both", "failed both"}) {
		t.Fatal(got)
	}
}

// missingOf is a read's missing addresses, each with the websites that name
// it: "bob@fixture.test<a.test,b.test".
func missingOf(e EmailDomain) []string {
	var out []string
	for _, m := range e.Missing {
		by := ""
		if m.NamedBy != nil {
			by = strings.Join(m.NamedBy.Domains, ",")
		}
		out = append(out, m.Address+"<"+by)
	}
	return out
}

// Another website's email changes, and a forwarder leads nowhere: its page
// and the other website's say so.
func TestForwardersToAddressesThatAreGone(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	setForward(t, s, a, "sales", "info@fixture.test", "bob@neighbour.test", "carol+x@neighbour.test", elsewhere)
	setForward(t, s, a, "team", "bob+team@neighbour.test")
	b := createFixtureNamed(t, s, "neighbour", "neighbour.test")
	read := func(id string) EmailDomain {
		t.Helper()
		e, err := s.email(ctx, id)
		if err == nil {
			e, err = checkedEmail(e, id)
		}
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	lost := func(want ...string) {
		t.Helper()
		var got []string
		for _, f := range read(a.ID).Forwarders {
			got = append(got, f.Lost...)
		}
		if !slices.Equal(got, want) {
			t.Fatal(got)
		}
	}
	// Email is off there: the mail goes to that domain's own server, and the
	// website is told what will be lost once it is on.
	lost()
	if e := read(b.ID); e.Hosted || e.Version != "" || !slices.Equal(missingOf(e), []string{"bob@neighbour.test<fixture.test", "carol@neighbour.test<fixture.test"}) || e.MissingMore != 0 {
		t.Fatalf("%+v", e)
	}
	e := enableEmailFixture(t, s, b, 200)
	if !slices.Equal(missingOf(e), []string{"bob@neighbour.test<fixture.test", "carol@neighbour.test<fixture.test"}) {
		t.Fatal(e.Missing)
	}
	lost("bob@neighbour.test", "carol+x@neighbour.test", "bob+team@neighbour.test")
	// No forwarder takes the place of the mailbox that is missing.
	if _, err := s.setForwarder(ctx, b.ID, ForwarderInput{b.Revision, "", "bob", true, []string{elsewhere}}, "test operator"); !errors.Is(err, ErrForwarderNamed) {
		t.Fatal(err)
	}
	createBox(t, s, b, "bob", 50)
	lost("carol+x@neighbour.test")
	// Two forwarders of one website lead to the mailbox: whoever deletes it is
	// told once, and not of forwarders of its own.
	setForward(t, s, b, "own", "bob@neighbour.test")
	if e = read(b.ID); !slices.Equal(missingOf(e), []string{"carol@neighbour.test<fixture.test"}) || len(e.Mailboxes) != 1 ||
		e.Mailboxes[0].NamedBy == nil || !slices.Equal(e.Mailboxes[0].NamedBy.Domains, []string{"fixture.test"}) || e.Mailboxes[0].NamedBy.More != 0 {
		t.Fatalf("%+v", e)
	}
	if e = read(a.ID); e.Mailboxes[0].NamedBy != nil {
		t.Fatalf("%+v", e.Mailboxes[0].NamedBy)
	}
	e = read(b.ID)
	if e, err := s.deleteMailbox(ctx, b.ID, DeleteMailboxInput{b.Revision, e.Version, "bob"}, "test operator"); err != nil || len(e.Missing) != 2 {
		t.Fatal(e, err)
	}
	lost("bob@neighbour.test", "carol+x@neighbour.test", "bob+team@neighbour.test")
	if missing := read(a.ID).Missing; missing != nil {
		t.Fatal(missing)
	}
	// A list made by hand may lead to a forwarder, whose mail arrives.
	f.addList(f.domainID(b.Domain), "byhand", "sales@fixture.test", "Gone@fixture.test", "gone@fixture.test")
	if missing := missingOf(read(a.ID)); !slices.Equal(missing, []string{"gone@fixture.test<neighbour.test"}) {
		t.Fatal(missing)
	}
}

// Any website's customer can name addresses of another's domain: what the page
// lists of them is bounded for each, and no stranger crowds out the website's
// own.
func TestMissingAddressesAreBounded(t *testing.T) {
	ctx := context.Background()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	lists := func(domain, prefix string, n int) {
		id := f.addDomain(domain)
		for i := range n {
			f.addList(id, fmt.Sprintf("many%d", i), fmt.Sprintf("%s%02d@fixture.test", prefix, i))
		}
	}
	read := func() EmailDomain {
		t.Helper()
		e, err := s.email(ctx, a.ID)
		if err == nil {
			e, err = checkedEmail(e, a.ID)
		}
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	// Names no mailbox can have, which could say anything.
	f.addList(f.addDomain("rude.test"), "say", "your-host-is-hacked!@fixture.test", "a--b..c@fixture.test", "call_{0900}@fixture.test")
	if e := read(); len(e.Missing) != 0 || e.MissingMore != 0 {
		t.Fatalf("%+v", e.Missing)
	}
	lists("stranger.test", "a", 50)
	if e := read(); len(e.Missing) != maxMissingOf || e.MissingMore != 30 || e.Missing[0].Address != "a00@fixture.test" {
		t.Fatalf("%+v %d", e.Missing, e.MissingMore)
	}
	// Another website's come after them, with whoever names the same.
	lists("other.test", "b", 2)
	f.addList(f.domainID("other.test"), "same", "a07@fixture.test")
	if e := read(); len(e.Missing) != maxMissingOf+2 || e.MissingMore != 30 || !slices.Contains(missingOf(e), "a07@fixture.test<other.test,stranger.test") {
		t.Fatalf("%v %d", missingOf(e), e.MissingMore)
	}
	for i := range 5 {
		lists(fmt.Sprintf("more%d.test", i), fmt.Sprintf("c%d", i), maxMissingOf)
	}
	f.addList(f.domainID(a.Domain), "own", "zz-own@fixture.test")
	if e := read(); len(e.Missing) != maxMissing || e.MissingMore != 53 || e.Missing[0].Address != "zz-own@fixture.test" {
		t.Fatalf("%v %d", missingOf(e), e.MissingMore)
	}
	// Many websites name one address: the first ten, and a count.
	for i := range maxNamedBy + 3 {
		f.addList(f.addDomain(fmt.Sprintf("w%02d.test", i)), "one", "zz-own@fixture.test")
	}
	if by := read().Missing[0].NamedBy; len(by.Domains) != maxNamedBy || by.More != 4 || by.Domains[0] != "fixture.test" {
		t.Fatalf("%+v", by)
	}
}

// Two people change one website's email at once.
func TestEmailChangesForWhatWasSeen(t *testing.T) {
	ctx := context.Background()
	const actor = "test operator"
	fixture := func(t *testing.T) (*store, *fakeStalwart, Account, map[string]func(version string) (EmailDomain, error)) {
		s, f, a := emailTestStore(t)
		enableEmailFixture(t, s, a, 200)
		createBox(t, s, a, "info", 50)
		createBox(t, s, a, "anna", 50)
		setForward(t, s, a, "sales", "info@fixture.test")
		return s, f, a, map[string]func(version string) (EmailDomain, error){
			"change": func(version string) (EmailDomain, error) {
				return s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, version, "sales", false, []string{elsewhere}}, actor)
			},
			"delete": func(version string) (EmailDomain, error) {
				return s.deleteForwarder(ctx, a.ID, DeleteForwarderInput{a.Revision, version, "sales"}, actor)
			},
			"mailbox": func(version string) (EmailDomain, error) {
				return s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, version, "info"}, actor)
			},
			"catch-all": func(version string) (EmailDomain, error) {
				return s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, version, "info"}, actor)
			},
			"catch-all off": func(version string) (EmailDomain, error) {
				return s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, version, ""}, actor)
			},
		}
	}
	for what, other := range map[string]func(f *fakeStalwart, domain string){
		"another forwarder":  func(f *fakeStalwart, d string) { f.addList(d, "team", elsewhere) },
		"another address":    func(f *fakeStalwart, d string) { f.lists[0].to = []string{"anna@fixture.test"} },
		"one forwarder less": func(f *fakeStalwart, d string) { f.lists = nil },
		"another mailbox": func(f *fakeStalwart, d string) {
			f.add(fakeMailObject{name: "bob", kind: "User", domain: d, quota: 50 << 20})
		},
		"another name": func(f *fakeStalwart, d string) { f.named("anna").name = "annie" },
		"a catch-all":  func(f *fakeStalwart, d string) { f.catchAll[d] = "anna@fixture.test" },
	} {
		s, f, a, changes := fixture(t)
		d := f.domainID(a.Domain)
		version := seen(t, s, a)
		other(f, d)
		before, rows, calls := f.forwards()+f.catchAll[d], emailActionsOf(t, s, a.ID), len(f.calls)
		for name, change := range changes {
			if _, err := change(version); err != ErrEmailStale || !errors.Is(err, ErrConflict) {
				t.Errorf("%s after %s: %v", name, what, err)
			}
		}
		if f.forwards()+f.catchAll[d] != before || !slices.Equal(emailActionsOf(t, s, a.ID), rows) || slices.ContainsFunc(f.calls[calls:], func(m string) bool { return strings.HasSuffix(m, "/set") }) {
			t.Error("something changed after", what)
		}
	}
	// A size does not count, and each answer has the version for the next.
	s, _, a, changes := fixture(t)
	version := seen(t, s, a)
	if _, err := s.setMailboxQuota(ctx, a.ID, MailboxQuotaInput{a.Revision, "info", 60}, actor); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"catch-all", "change", "delete", "mailbox"} {
		e, err := changes[name](version)
		if err != nil || e.Version == version {
			t.Fatal(name, e, err)
		}
		version = e.Version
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
	if _, err := s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, seen(t, s, a), "info"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	// Only a forwarder is left in the domain: it still hosts email.
	if _, err := s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "info"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	setForward(t, s, a, "sales", elsewhere)
	if _, err := s.delete(ctx, a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "Synthetic verification"}, "test operator"); err != ErrEmailHosted {
		t.Fatal(err)
	}
	createBox(t, s, a, "info", 50)
	if _, err := s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, seen(t, s, a), "info"}, "test operator"); err != nil {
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
	e, err := s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, seen(t, s, a), "info"}, "test operator")
	if err != nil || !e.ForwardersOff || len(e.Mailboxes) != 1 || e.CatchAll != "info@fixture.test" {
		t.Fatal(e, err)
	}
	if _, err = checkedEmail(e, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, "", "sales", true, []string{elsewhere}}, "test operator"); err != ErrForwardersOff {
		t.Fatal(err)
	}
	if _, err = s.deleteForwarder(ctx, a.ID, DeleteForwarderInput{a.Revision, seen(t, s, a), "sales"}, "test operator"); err != ErrForwardersOff {
		t.Fatal(err)
	}
	if e, err = s.deleteMailbox(ctx, a.ID, DeleteMailboxInput{a.Revision, seen(t, s, a), "info"}, "test operator"); err != nil || e.CatchAll != "" {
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
	if _, err := s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, seen(t, s, a), "info"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	a, err := s.setState(ctx, a.ID, StateInput{"suspended", a.Revision, "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if f.forwards() != "sales>anna@else.test" || f.catchAll[f.domainID(a.Domain)] != "info@fixture.test" {
		t.Fatal("a suspend changed them", f.forwards(), f.catchAll)
	}
	if _, err = s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, seen(t, s, a), "sales", false, []string{"x@else.test"}}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err = s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, seen(t, s, a), "info"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err = s.setCatchAll(ctx, a.ID, CatchAllInput{a.Revision, seen(t, s, a), ""}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.deleteForwarder(ctx, a.ID, DeleteForwarderInput{a.Revision, seen(t, s, a), "sales"}, "test operator"); err != nil {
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
	if _, err = s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, "", "more", true, []string{elsewhere}}, "test operator"); err != ErrForwarderLimit {
		t.Fatal(err)
	}
	if _, err = s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, "", "empty", true, []string{elsewhere}}, "test operator"); err != ErrForwarderTaken {
		t.Fatal(err)
	}
	if _, err = s.setForwarder(ctx, a.ID, ForwarderInput{a.Revision, seen(t, s, a), "f1", false, []string{"x@else.test"}}, "test operator"); err != nil {
		t.Fatal(err)
	}
}

func TestClientRefusesForwardersTheBrokerWouldNotGive(t *testing.T) {
	s, _, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 200)
	createBox(t, s, a, "info", 50)
	setForward(t, s, a, "sales", elsewhere)
	for name, spoil := range map[string]func(e *EmailDomain){
		"none":                  func(e *EmailDomain) { e.Forwarders = nil },
		"no address":            func(e *EmailDomain) { e.Forwarders[0].To = nil },
		"a bad address":         func(e *EmailDomain) { e.Forwarders[0].To = []string{"<script>"} },
		"a mailbox's name":      func(e *EmailDomain) { e.Forwarders[0].Name = "info" },
		"a bad catch-all":       func(e *EmailDomain) { e.CatchAll = "info" },
		"no version":            func(e *EmailDomain) { e.Version = "" },
		"an address it has not": func(e *EmailDomain) { e.Forwarders[0].Lost = []string{"x@else.test"} },
		"another's address":     func(e *EmailDomain) { e.Missing = []MissingAddress{{Address: "info@else.test"}} },
		"what is no address":    func(e *EmailDomain) { e.Missing = []MissingAddress{{Address: "<b>@fixture.test"}} },
		"what is no mailbox":    func(e *EmailDomain) { e.Missing = []MissingAddress{{Address: "a!b@fixture.test"}} },
		"websites that are none": func(e *EmailDomain) {
			e.Missing = []MissingAddress{{"x@fixture.test", &NamedBy{Domains: []string{"<b>"}}}}
		},
		"a mailbox named by nobody": func(e *EmailDomain) { e.Mailboxes[0].NamedBy = &NamedBy{} },
		"less than none":            func(e *EmailDomain) { e.MissingMore = -1 },
		"too many": func(e *EmailDomain) {
			e.Missing = slices.Repeat([]MissingAddress{{Address: "x@fixture.test"}}, maxMissing+1)
		},
		"forwarders that are off": func(e *EmailDomain) { e.ForwardersOff = true },
		"forwarders and no domain": func(e *EmailDomain) {
			e.Hosted, e.Mailboxes, e.Records, e.AllowanceMB, e.Version = false, []Mailbox{}, []DNSRecordSet{}, 0, ""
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
