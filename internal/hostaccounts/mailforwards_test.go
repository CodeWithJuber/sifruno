//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	oldUAPI           = "/usr/local/cpanel/bin/uapi --output=json --user=fixtureacct Email "
	oldForwarders     = oldUAPI + "list_forwarders domain=fixture.test"
	oldDefault        = oldUAPI + "list_default_address user=fixtureacct domain=fixture.test"
	oldDomainForward  = oldUAPI + "list_domain_forwarders domain=fixture.test"
	oldAutoresponders = oldUAPI + "list_auto_responders domain=fixture.test"
	oldLists          = oldUAPI + "list_lists domain=fixture.test"
)

var oldForwardCalls = []string{oldForwarders, oldDefault, oldDomainForward, oldAutoresponders, oldLists}

// oldRows is an answer of the old server: a line for each group of as many
// texts as there are fields.
func oldRows(fields string, texts ...string) string {
	names, rows := strings.Fields(fields), []map[string]string{}
	for line := range slices.Chunk(texts, len(names)) {
		row := map[string]string{}
		for i, name := range names {
			row[name] = line[i]
		}
		rows = append(rows, row)
	}
	raw, _ := json.Marshal(rows)
	return `{"result":{"status":1,"errors":null,"data":` + string(raw) + `}}`
}

// forwards sets the old server's forwarders: name, destination, and so on.
func (p *movePeer) forwards(pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		pairs[i] += "@fixture.test"
	}
	p.old.answers[oldForwarders] = oldRows("dest forward", pairs...)
}

func (p *movePeer) fallback(text string) {
	p.old.answers[oldDefault] = oldRows("domain defaultaddress", "fixture.test", text)
}

func (p *movePeer) forward(name string, to ...string) error {
	_, err := p.s.setForwarder(context.Background(), p.a.ID, ForwarderInput{p.a.Revision, "", name, true, to}, "test operator")
	return err
}

func (p *movePeer) catchAll(t *testing.T, name string) error {
	t.Helper()
	_, err := p.s.setCatchAll(context.Background(), p.a.ID, CatchAllInput{p.a.Revision, seen(t, p.s, p.a), name}, "test operator")
	return err
}

func saidOf(f OldForwarder) string {
	return strings.TrimSpace(fmt.Sprintf("%s %s %s", f.Status, strings.Join(f.To, "+"), f.Why))
}

// forwarding is what a look says of each forwarder, by name.
func (p *movePeer) forwarding(t *testing.T) map[string]string {
	t.Helper()
	l := p.look(t)
	if !l.valid() || l.Forwarding == nil {
		t.Fatalf("not an answer: %+v", l.Forwarding)
	}
	out := map[string]string{}
	for _, f := range l.Forwarding.Forwarders {
		out[f.Name] = saidOf(f)
	}
	return out
}

func (p *movePeer) says(t *testing.T, want map[string]string) {
	t.Helper()
	got := p.forwarding(t)
	for name, words := range want {
		if got[name] != words {
			t.Errorf("%s: %s, want %s", name, got[name], words)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s: %s, want none", name, got[name])
		}
	}
}

// Every form of a forwarder, before anything is here.
func TestOldForwarders(t *testing.T) {
	p := moveFixture(t)
	var many []string
	for i := range maxForwardTo + 1 {
		many = append(many, "many", fmt.Sprintf("p%02d@a.example", i), "through", "many@fixture.test")
	}
	p.forwards(append(many,
		// One address, several destinations.
		"team", "b@a.example", "team", "A@a.example",
		"local", "info@fixture.test", "local", "x@a.example",
		// Forwarders of forwarders, two ways to one address among them.
		"boss", "team@fixture.test", "boss", "deputy@fixture.test", "deputy", "b@a.example", "deputy", "c@a.example",
		// info is a mailbox and passes its mail on, to itself too.
		"info", "me@a.example", "info", "info@fixture.test", "office", "info@fixture.test",
		// sales is a mailbox that leads to itself alone: a mailbox.
		"sales", "sales@fixture.test",
		"round", "about@fixture.test", "about", "round@fixture.test", "about", "x@a.example",
		"self", "self@fixture.test",
		"dangling", "nobody@fixture.test",
		"tagged", "info+shop@fixture.test", "tagged2", "team+shop@fixture.test",
		// Unless the old server forwards the whole name.
		"vip+x", "y@a.example", "viavip", "vip+x@fixture.test",
		"ticket", "|/home/fixtureacct/bin/ticket --key=s3cret", "ticket", "x@a.example",
		"viaticket", "ticket@fixture.test",
		"desk", "|/home/fixtureacct/bin/ticket --key=s3cret",
		"archive", "/home/fixtureacct/s3cret", "gone", ":fail: ask s3cret", "hole", ":blackhole:", "later", ":defer:",
		"many2", ":include:/home/fixtureacct/s3cret", "user", "fixtureacct", "odd", "no words s3cret",
		"umlaut", "jürgen@a.example", "quoted", `"x y"@a.example`, "panel", "admin@sifruno.invalid", "impossible", "_x@fixture.test", "tag", "+x@fixture.test",
		"a+b", "x@a.example", "c+d", "x@a.example", "*", "x@a.example",
	)...)
	want := map[string]string{
		"team":       "free a@a.example+b@a.example",
		"local":      "needs_mailbox info@fixture.test+me@a.example+x@a.example",
		"boss":       "free a@a.example+b@a.example+c@a.example",
		"deputy":     "free b@a.example+c@a.example",
		"info":       "mailbox me@a.example",
		"office":     "needs_mailbox info@fixture.test+me@a.example",
		"round":      "stays x@a.example circle",
		"about":      "stays x@a.example circle",
		"self":       "stays  circle",
		"dangling":   "needs_mailbox nobody@fixture.test",
		"tagged":     "needs_mailbox info@fixture.test+me@a.example",
		"tagged2":    "free a@a.example+b@a.example",
		"vip+x":      "stays y@a.example name",
		"viavip":     "free y@a.example",
		"ticket":     "stays x@a.example program",
		"viaticket":  "stays x@a.example program",
		"desk":       "mailbox  program",
		"archive":    "stays  file",
		"gone":       "stays  fail",
		"hole":       "stays  blackhole",
		"later":      "stays  defer",
		"many2":      "stays  include",
		"user":       "stays  user",
		"odd":        "stays  unknown",
		"umlaut":     "stays  unknown",
		"quoted":     "stays  unknown",
		"impossible": "stays  unknown",
		"tag":        "stays  unknown",
		"a+b":        "mailbox x@a.example name",
		"c+d":        "stays x@a.example name",
		"*":          "stays x@a.example name",
	}
	ten := make([]string, maxForwardTo)
	for i := range ten {
		ten[i] = fmt.Sprintf("p%02d@a.example", i)
	}
	want["many"], want["through"] = "stays "+strings.Join(ten, "+")+" many", "stays "+strings.Join(ten, "+")+" many"
	// The panel's own domain, whatever it is called.
	p.old.answers[oldForwarders] = strings.ReplaceAll(p.old.answers[oldForwarders], "sifruno.invalid", emailPanelDomain)
	want["panel"] = "stays  unknown"
	p.says(t, want)
	// A mailbox is one in whatever case the old server writes it.
	p.old.answers[oldList] = strings.Replace(p.old.answers[oldList], "info@", "INFO@", 1)
	p.says(t, want)
	if raw, _ := json.Marshal(p.look(t)); bytes.Contains(raw, []byte("s3cret")) || bytes.Contains(raw, []byte("ticket --")) {
		t.Error("the answer has what stood in a destination")
	}
}

// What the look calls free can be made with the routes there are, and
// nothing else can, until what it lacks is here.
func TestOldForwardersAreMadeAsAnyOther(t *testing.T) {
	p := moveFixture(t)
	p.forwards("team", "a@a.example", "boss", "team@fixture.test", "boss", "info@fixture.test", "office", "info@fixture.test", "shop", "x@a.example", "locked", "x@a.example", "former", "x@a.example")
	p.fallback("Info@fixture.test")
	make := func() {
		t.Helper()
		for _, f := range p.look(t).Forwarding.Forwarders {
			if f.Status == OldForwardMailbox {
				continue // nothing refuses it: the page offers none
			}
			err := p.forward(f.Name, f.To...)
			switch {
			case f.Status == OldForwardFree && err != nil:
				t.Errorf("%s is free: %v", f.Name, err)
			case f.Status == OldForwardNeeds && !errors.Is(err, ErrForwardTo):
				t.Errorf("%s needs a mailbox: %v", f.Name, err)
			case f.Status == OldForwardTaken && !errors.Is(err, ErrMailboxTaken), (f.Status == OldForwardHere || f.Status == OldForwardOther) && !errors.Is(err, ErrForwarderTaken):
				t.Errorf("%s %s: %v", f.Name, f.Status, err)
			}
		}
	}
	// Made by hand before: one of another name's mailbox, one that leads
	// elsewhere.
	createBox(t, p.s, p.a, "former", 100)

	if err := p.forward("shop", "y@a.example"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"team": "free a@a.example", "boss": "needs_mailbox a@a.example+info@fixture.test", "office": "needs_mailbox info@fixture.test", "shop": "other x@a.example", "locked": "mailbox x@a.example", "former": "taken x@a.example"}
	p.says(t, want)
	if d := p.look(t).Forwarding.Default; d.Status != OldForwardNeeds || d.Name != "info" || !errors.Is(p.catchAll(t, "info"), ErrMailboxNotFound) {
		t.Errorf("%+v", d)
	}
	make()
	want["team"] = "here a@a.example"
	p.says(t, want)

	if _, err := p.bring(keep("info")); err != nil {
		t.Fatal(err)
	}
	want["boss"], want["office"] = "free a@a.example+info@fixture.test", "free info@fixture.test"
	p.says(t, want)
	make()
	want["boss"], want["office"] = "here a@a.example+info@fixture.test", "here info@fixture.test"
	p.says(t, want)

	if d := p.look(t).Forwarding.Default; d.Status != OldForwardFree || d.Name != "info" {
		t.Errorf("%+v", d)
	}
	if err := p.catchAll(t, "info"); err != nil {
		t.Fatal(err)
	}
	if d := p.look(t).Forwarding.Default; d.Status != OldForwardHere || d.Name != "info" {
		t.Errorf("%+v", d)
	}
}

func TestOldDefaultAddress(t *testing.T) {
	p := moveFixture(t)
	if _, err := p.bring(keep("info"), keep("sales")); err != nil {
		t.Fatal(err)
	}
	p.forwards("team", "a@a.example", "sales", "x@a.example")
	said := func() string {
		t.Helper()
		l := p.look(t)
		if !l.valid() || l.Forwarding.Default == nil {
			t.Fatalf("not an answer: %+v", l.Forwarding)
		}
		d := l.Forwarding.Default
		return strings.TrimSpace(d.Status + " " + d.Name + " " + strings.Join(d.To, "+") + " " + d.Why)
	}
	for text, want := range map[string]string{
		"info@fixture.test": "free info", "sales@fixture.test": "free sales", "gone@fixture.test": "needs_mailbox gone",
		"": "none", ":fail: No such person at this address": "none", `":fail: No such person"`: "none",
		":blackhole:": "stays   blackhole", "fixtureacct": "stays   user", "|/home/fixtureacct/s3cret": "stays   program",
		"me@a.example": "stays  me@a.example address", "team@fixture.test": "stays  team@fixture.test address", "info+all@fixture.test": "stays  info+all@fixture.test address",
		"info@fixture.test,me@a.example": "stays  info@fixture.test+me@a.example address", "jürgen@a.example": "stays   unknown",
	} {
		if p.fallback(text); said() != want {
			t.Errorf("%s: %s, want %s", text, said(), want)
		}
	}
	p.old.answers[oldDefault] = `{"result":{"status":1,"data":[]}}`
	if got := said(); got != "none" {
		t.Error(got)
	}
	// Another catch-all is here, and is not replaced without a word.
	if err := p.catchAll(t, "sales"); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{"info@fixture.test": "other info", "fixtureacct": "other   user", "sales@fixture.test": "here sales", ":fail:": "none"} {
		if p.fallback(text); said() != want {
			t.Errorf("%s: %s, want %s", text, said(), want)
		}
	}
	if err := p.catchAll(t, ""); err != nil {
		t.Fatal(err)
	}
	// "Any domain forwarders you set override the default address settings."
	p.old.answers[oldDomainForward] = oldRows("dest forward", "fixture.test", "elsewhere.example")
	for text, want := range map[string]string{"info@fixture.test": "stays info  domain", ":fail:": "none"} {
		if p.fallback(text); said() != want || p.look(t).Forwarding.DomainTo != "elsewhere.example" {
			t.Errorf("%s: %s, want %s", text, said(), want)
		}
	}
}

// What cannot be read is told as that, and spoils nothing else.
func TestOldForwardersUnread(t *testing.T) {
	names := "a+b name new, desk free new, info free old, locked free new, sales free old"
	set := func(p *movePeer) {
		p.forwards("team", "a@a.example")
		p.fallback("info@fixture.test")
		p.old.answers[oldAutoresponders] = oldRows("email subject", "info@fixture.test", "s3cret")
		p.old.answers[oldLists] = oldRows("list listadmin", "news@fixture.test", "s3cret")
	}
	p := moveFixture(t)
	set(p)
	l := p.look(t)
	if o := l.Forwarding; len(o.Unread) != 0 || len(o.Forwarders) != 1 || o.Default == nil || fmt.Sprint(o.Autoresponders, o.Lists) != "[info] [news]" || statusOf(l) != names {
		t.Fatalf("%+v", o)
	}
	for call, part := range map[string]string{oldForwarders: OldPartForwarders, oldDefault: OldPartDefault, oldDomainForward: OldPartDomain, oldAutoresponders: OldPartAutoresponders, oldLists: OldPartLists} {
		for name, spoil := range map[string]func(p *movePeer){
			"a tool that fails": func(p *movePeer) { p.old.fails = map[string]fakeFailure{call: {"s3cret", 1}} },
			"cPanel says no":    func(p *movePeer) { p.old.answers[call] = `{"result":{"status":0,"errors":["s3cret"],"data":null}}` },
			"no JSON":           func(p *movePeer) { p.old.answers[call] = "s3cret" },
			"another domain": func(p *movePeer) {
				p.old.answers[call] = oldRows("dest forward domain defaultaddress email list", "a@other.test", "a@other.test", "other.test", "a@other.test", "a@other.test", "a@other.test")
			},
		} {
			p := moveFixture(t)
			set(p)
			spoil(p)
			l, err := p.routes().LookMailMove(context.Background(), p.a.ID, MailMoveLookInput{p.migration, p.a.Revision}, "test operator")
			if err != nil || statusOf(l) != names || !slices.Equal(l.Forwarding.Unread, []string{part}) || (l.Forwarding.Default == nil) != (part == OldPartDefault) || (len(l.Forwarding.Forwarders) == 0) != (part == OldPartForwarders) {
				t.Errorf("%s, %s: %+v %v", part, name, l.Forwarding, err)
			}
		}
	}

	// A server that no longer answers is not asked four times more.
	p = moveFixture(t)
	set(p)
	asked := 0
	p.s.migrate = &slowOld{p.old, func(left time.Duration) error {
		if asked++; asked > 4 {
			return ErrUnavailable
		}
		return nil
	}}
	if l := p.look(t); asked != 5 || len(l.Forwarding.Unread) != 5 || statusOf(l) != names || !l.valid() {
		t.Errorf("%d commands, %+v", asked, l.Forwarding)
	}

	// A domain without mailboxes can still have forwarders.
	p = moveFixture(t)
	set(p)
	p.old.answers[oldList] = `{"result":{"status":1,"data":[]}}`
	if l := p.look(t); len(l.Mailboxes) != 0 || len(l.Forwarding.Forwarders) != 1 {
		t.Errorf("%+v", l)
	}
}

// The mail server's setup is older than forwarders: the broker cannot see
// which are here, and says nothing of them that it does not know.
func TestOldForwardersWithoutTheRight(t *testing.T) {
	p := moveFixture(t)
	p.forwards("team", "a@a.example", "office", "info@fixture.test")
	p.mail.oldRole = true
	p.says(t, map[string]string{"team": "free a@a.example", "office": "needs_mailbox info@fixture.test"})
	if err := p.forward("team", "a@a.example"); !errors.Is(err, ErrForwardersOff) {
		t.Error(err)
	}
}

// Other people's addresses are in the answer alone, and a command's text is
// not even there.
func TestOldForwardersAreNotKept(t *testing.T) {
	p := moveFixture(t)
	log := captureRecoveryLog(t)
	c := p.routes()
	var said strings.Builder
	look := func() {
		l, err := c.LookMailMove(context.Background(), p.a.ID, MailMoveLookInput{p.migration, p.a.Revision}, "test operator")
		if raw, _ := json.Marshal(l); bytes.Contains(raw, []byte("s3cret")) {
			t.Error("the answer has a command")
		}
		fmt.Fprintln(&said, err)
	}
	p.forwards("team", "private-person@a.example", "ticket", "|/bin/s3cret private-person@a.example")
	p.fallback("private-person@a.example")
	look()
	if got := p.forwarding(t)["team"]; got != "free private-person@a.example" {
		t.Fatal(got)
	}
	for _, call := range oldForwardCalls {
		p.old.fails = map[string]fakeFailure{call: {"s3cret private-person@a.example", 1}}
		look()
		p.old.fails = map[string]fakeFailure{call: {"s3cret private-person@a.example", 255}}
		look()
		p.old.fails = nil
		was := p.old.answers[call]
		p.old.answers[call] = "s3cret private-person@a.example"
		look()
		p.old.answers[call] = was
	}
	places := map[string]string{"the errors": said.String(), "the log": log.String(), "the commands": strings.Join(p.old.commands, "\n")}
	if err := filepath.WalkDir(p.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		places[path] = string(raw)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(places[filepath.Join(p.s.opts.StateDir, "hostaccounts.db")], "enabled") {
		t.Fatal("the search does not reach the broker's state")
	}
	for place, content := range places {
		if strings.Contains(content, "private-person") || strings.Contains(content, "s3cret") {
			t.Errorf("%s has what the old server said", place)
		}
	}
}

// As much as an old server can say still reaches the panel.
func TestOldForwardersAtTheirMost(t *testing.T) {
	p := moveFixture(t)
	var pairs []string
	long := strings.Repeat("&", 60)
	hub := []string{}
	for i := range maxForwardTo {
		hub = append(hub, fmt.Sprintf("%s%02d@%s.example", long, i, strings.Repeat("a", 60)))
	}
	pairs = append(pairs, "hub", strings.Join(hub, ","))
	for i := range 999 {
		pairs = append(pairs, fmt.Sprintf("n%03d", i), "hub@fixture.test")
	}
	p.forwards(pairs...)
	l, err := p.routes().LookMailMove(context.Background(), p.a.ID, MailMoveLookInput{p.migration, p.a.Revision}, "test operator")
	if err != nil || len(l.Forwarding.Forwarders) != 1000 || len(l.Forwarding.Forwarders[999].To) != maxForwardTo {
		t.Fatal(err)
	}
	// A ladder of forwarders, each with two ways to the next, is walked once.
	pairs = nil
	for i := range 499 {
		pairs = append(pairs, fmt.Sprintf("a%03d", i), fmt.Sprintf("a%03d@fixture.test,b%03d@fixture.test", i+1, i+1), fmt.Sprintf("b%03d", i), fmt.Sprintf("a%03d@fixture.test,b%03d@fixture.test", i+1, i+1))
	}
	pairs = append(pairs, "a499", "x@a.example", "b499", "y@a.example")
	p.forwards(pairs...)
	began := time.Now()
	if got := p.forwarding(t)["a000"]; got != "free x@a.example+y@a.example" || time.Since(began) > 20*time.Second {
		t.Error(got, time.Since(began))
	}
}

// An answer the broker would not give is none, and an older broker's, which
// has nothing of it, is one.
func TestOldForwardingValid(t *testing.T) {
	good := func() *OldForwarding {
		return &OldForwarding{Unread: []string{}, Forwarders: []OldForwarder{{"team", "free", []string{"a@a.example"}, ""}}, Default: &OldDefault{"free", "info", []string{}, ""}, Autoresponders: []string{"info"}, Lists: []string{}}
	}
	if !(*OldForwarding)(nil).valid() || !good().valid() {
		t.Fatal("a good one was refused")
	}
	for name, spoil := range map[string]func(o *OldForwarding){
		"no forwarders":              func(o *OldForwarding) { o.Forwarders = nil },
		"no lists":                   func(o *OldForwarding) { o.Lists = nil },
		"no autoresponders":          func(o *OldForwarding) { o.Autoresponders = nil },
		"nothing of what was unread": func(o *OldForwarding) { o.Unread = nil },
		"an unread part of no name":  func(o *OldForwarding) { o.Unread = []string{"x"} },
		"a default that is unread":   func(o *OldForwarding) { o.Unread = []string{"default"} },
		"no default":                 func(o *OldForwarding) { o.Default = nil },
		"a domain that is none":      func(o *OldForwarding) { o.DomainTo = "<b>" },
		"a list without a name":      func(o *OldForwarding) { o.Lists = []string{""} },
		"a name with a bell":         func(o *OldForwarding) { o.Autoresponders = []string{"a\a"} },
		"a free one of a bad name":   func(o *OldForwarding) { o.Forwarders[0].Name = "a+b" },
		"a free one to nobody":       func(o *OldForwarding) { o.Forwarders[0].To = []string{} },
		"a free one with a reason":   func(o *OldForwarding) { o.Forwarders[0].Why = "program" },
		"an address that is none":    func(o *OldForwarding) { o.Forwarders[0].Status, o.Forwarders[0].To = "mailbox", []string{"|/bin/sh"} },
		"eleven addresses": func(o *OldForwarding) {
			o.Forwarders[0].Status, o.Forwarders[0].To = "mailbox", slices.Repeat([]string{"a@a.example"}, 11)
		},
		"one that stays for nothing": func(o *OldForwarding) { o.Forwarders[0].Status = "stays" },
		"a reason unknown":           func(o *OldForwarding) { o.Forwarders[0].Status, o.Forwarders[0].Why = "stays", "|/bin/sh" },
		"a status unknown":           func(o *OldForwarding) { o.Forwarders[0].Status = "none" },
		"a default without a name":   func(o *OldForwarding) { o.Default.Name = "" },
		"a default of a bad name":    func(o *OldForwarding) { o.Default.Name = "a+b" },
		"a default with a reason":    func(o *OldForwarding) { o.Default.Why = "user" },
		"a default that stays":       func(o *OldForwarding) { o.Default.Status = "stays" },
		"a default to no address":    func(o *OldForwarding) { o.Default.Status, o.Default.To = "other", []string{"x"} },
		"a default without a list":   func(o *OldForwarding) { o.Default.To = nil },
		"a default's status unknown": func(o *OldForwarding) { o.Default.Status = "mailbox" },
	} {
		o := good()
		if spoil(o); o.valid() {
			t.Errorf("%s was taken", name)
		}
	}
}
