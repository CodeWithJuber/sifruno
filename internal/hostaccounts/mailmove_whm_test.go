//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"sifruno/internal/cpsource"
)

// Moving mailboxes over a migration with the old server's WHM login: the panel
// hands on what WHM says, and only files are read over SSH.

// overWHM connects p with the WHM login. WHM says what the old server's tools
// would.
func (p *movePeer) overWHM(t *testing.T) {
	t.Helper()
	p.migration = p.connectVia(t, ViaWHM)
	p.old.commands = nil
	p.answers = func() *CPanelAnswers {
		said := func(command string) json.RawMessage { return json.RawMessage(p.old.answers[command]) }
		return &CPanelAnswers{Site: said(oldOwner), Mailboxes: said(oldList), Forwarders: said(oldForwarders), DefaultAddress: said(oldDefault),
			DomainForwarder: said(oldDomainForward), Autoresponders: said(oldAutoresponders), MailingLists: said(oldLists)}
	}
}

// answered changes one of WHM's answers.
func (p *movePeer) answered(change func(a *CPanelAnswers)) {
	from := p.answers
	p.answers = func() *CPanelAnswers { a := from(); change(a); return a }
}

func (p *movePeer) noTool(t *testing.T) {
	t.Helper()
	if len(p.old.commands) == 0 {
		t.Error("nothing was read on the old server")
	}
	for _, command := range p.old.commands {
		if strings.Contains(command, "/usr/local/cpanel/") {
			t.Errorf("a cPanel tool ran over SSH: %s", command)
		}
	}
}

// Both ways show the same and bring the same.
func TestMailMoveOverWHM(t *testing.T) {
	ctx := context.Background()
	fixture := func(over func(p *movePeer)) *movePeer {
		p := moveFixture(t)
		p.forwards("team", "b@a.example", "team", "info@fixture.test", "sales", "me@a.example", "job", "|/usr/bin/job --key s3cret")
		p.fallback("info@fixture.test")
		p.old.answers[oldDomainForward] = oldRows("dest forward", "fixture.test", "other.test")
		p.old.answers[oldAutoresponders] = oldRows("email subject", "info@fixture.test", "s3cret")
		p.old.answers[oldLists] = oldRows("list listadmin", "news@fixture.test", "s3cret")
		over(p)
		return p
	}
	ssh, whm := fixture(func(*movePeer) {}), fixture(func(p *movePeer) { p.overWHM(t) })
	a, b := ssh.look(t), whm.look(t)
	if len(a.Mailboxes) != 5 || len(a.Forwarding.Forwarders) != 3 || len(a.Forwarding.Unread) != 0 || a.Forwarding.DomainTo != "other.test" || !reflect.DeepEqual(a, b) {
		t.Errorf("over SSH %+v %+v\nover WHM %+v %+v", a, a.Forwarding, b, b.Forwarding)
	}
	for _, p := range []*movePeer{ssh, whm} {
		if m, err := p.bring(keep("info"), BringMailbox{"locked", 200, "new", testMailPassword}); err != nil || brought(m) != "[{info ready old  false} {locked ready new  false}]" || !p.opens("info", oldPasswordOf("info")) {
			t.Errorf("%s %v", brought(m), err)
		}
	}
	whm.noTool(t)
	// The files with the passwords and the mail are the account's own to read.
	if want := []string{oldShadow, oldForms, oldShadow}; !slices.Equal(whm.old.commands, want) {
		t.Errorf("%q", whm.old.commands)
	}
	// And through the routes, as the panel asks.
	whm = fixture(func(p *movePeer) { p.overWHM(t) })
	c := whm.routes()
	if l, err := c.LookMailMove(ctx, whm.a.ID, MailMoveLookInput{whm.migration, whm.a.Revision, whm.cpanel()}, "test operator"); err != nil || !reflect.DeepEqual(a, l) {
		t.Errorf("%+v %v", l, err)
	}
	if m, err := c.BringMailboxes(ctx, whm.a.ID, MailMoveInput{whm.migration, whm.a.Revision, []BringMailbox{keep("info")}, whm.cpanel()}, "test operator"); err != nil || brought(m) != "[{info ready old  false}]" {
		t.Errorf("%s %v", brought(m), err)
	}
}

// The broker takes WHM's answers for a migration with its login and for no
// other, all it needs of them, and only those about the website's domain.
func TestMailMoveChecksWHMsAnswers(t *testing.T) {
	ctx := context.Background()
	refused := func(p *movePeer) (string, string) {
		_, look := p.s.lookMailMove(ctx, p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, p.cpanel()}, "test operator")
		_, bring := p.bring(keep("info"))
		if look == nil || bring == nil || len(p.mail.accounts) != 0 || len(p.old.commands) != 0 {
			t.Fatalf("a look %v, a move %v, commands %q", look, bring, p.old.commands)
		}
		say := func(err error) string {
			var failed *MigrationError
			if errors.As(err, &failed) {
				return failed.Step
			}
			return err.Error()
		}
		return say(look), say(bring)
	}
	large := func(raw json.RawMessage) json.RawMessage {
		return append(slices.Clone(raw), bytes.Repeat([]byte(" "), cpsource.MaxOutput)...)
	}
	invalid := ErrInvalid.Error()
	for name, c := range map[string]struct {
		change func(p *movePeer)
		want   string
	}{
		"no answers":           {func(p *movePeer) { p.answers = nil }, invalid},
		"none for the domain":  {func(p *movePeer) { p.answered(func(a *CPanelAnswers) { a.Site = nil }) }, "whm_output"},
		"none for the list":    {func(p *movePeer) { p.answered(func(a *CPanelAnswers) { a.Mailboxes = nil }) }, "whm_output"},
		"a domain too large":   {func(p *movePeer) { p.answered(func(a *CPanelAnswers) { a.Site = large(a.Site) }) }, "whm_output"},
		"a list too large":     {func(p *movePeer) { p.answered(func(a *CPanelAnswers) { a.Mailboxes = large(a.Mailboxes) }) }, "whm_output"},
		"a list that is none":  {func(p *movePeer) { p.answered(func(a *CPanelAnswers) { a.Mailboxes = json.RawMessage(`"x"`) }) }, "cpanel_output"},
		"cPanel lists nothing": {func(p *movePeer) { p.old.answers[oldList] = `{"result":{"status":0,"errors":["No."],"data":null}}` }, "mail_list"},
		"no such domain":       {func(p *movePeer) { p.old.answers[oldOwner] = `{"metadata":{"result":0}}` }, "mail_domain"},
		"another domain's account": {func(p *movePeer) {
			p.old.answers[oldOwner] = `{"metadata":{"result":1},"data":{"userdata":{"user":"other","homedir":"/home/other","servername":"other.test","serveralias":"www.other.test my-fixture.test"}}}`
		}, "cpanel_output"},
		"a home that leads out": {func(p *movePeer) {
			p.old.answers[oldOwner] = `{"metadata":{"result":1},"data":{"userdata":{"user":"other","homedir":"/home/x/../other","servername":"fixture.test"}}}`
		}, "cpanel_output"},
		"over SSH":                {func(p *movePeer) { p.migration = p.connect(t) }, invalid},
		"a server without cPanel": {func(p *movePeer) { p.migration, p.answers = p.connectVia(t, ViaServer), nil }, invalid},
	} {
		p := moveFixture(t)
		p.overWHM(t)
		c.change(p)
		if look, bring := refused(p); look != c.want || bring != c.want {
			t.Errorf("%s: a look %s, a move %s", name, look, bring)
		}
	}

	// Another domain of the account is served under a name of cPanel's own.
	p := moveFixture(t)
	p.overWHM(t)
	p.old.answers[oldOwner] = `{"metadata":{"result":1},"data":{"userdata":{"user":"fixtureacct","homedir":"/home/fixtureacct","servername":"fixture.main.test","serveralias":"www.fixture.test fixture.test"}}}`
	if l := p.look(t); len(l.Mailboxes) != 5 {
		t.Errorf("%+v", l)
	}

	// What it says of forwarders can be missing or not to be read: that part
	// is unread and the look stands, as over SSH.
	for part, at := range map[string]func(a *CPanelAnswers) *json.RawMessage{
		OldPartForwarders: func(a *CPanelAnswers) *json.RawMessage { return &a.Forwarders }, OldPartDefault: func(a *CPanelAnswers) *json.RawMessage { return &a.DefaultAddress },
		OldPartDomain: func(a *CPanelAnswers) *json.RawMessage { return &a.DomainForwarder }, OldPartAutoresponders: func(a *CPanelAnswers) *json.RawMessage { return &a.Autoresponders },
		OldPartLists: func(a *CPanelAnswers) *json.RawMessage { return &a.MailingLists },
	} {
		for name, raw := range map[string]string{"nothing": "", "too much": string(large(json.RawMessage(`{}`))), "cPanel says no": `{"result":{"status":0,"data":null}}`,
			"another domain": oldRows("dest forward domain defaultaddress email list", "a@other.test", "a@other.test", "other.test", "a@other.test", "a@other.test", "a@other.test")} {
			p := moveFixture(t)
			p.overWHM(t)
			p.answered(func(a *CPanelAnswers) { *at(a) = json.RawMessage(raw) })
			if l := p.look(t); len(l.Mailboxes) != 5 || !slices.Equal(l.Forwarding.Unread, []string{part}) || !l.valid() {
				t.Errorf("%s, %s: %+v", part, name, l.Forwarding)
			}
		}
	}
}

// A request is as large as WHM's answers only while there is a migration with
// the WHM login.
func TestMailMoveRequestForWHM(t *testing.T) {
	ctx := context.Background()
	p := moveFixture(t)
	c := p.routes()
	if got := p.s.mailMoveBound(1, 2); got != 1 {
		t.Error("only a migration over SSH is open: ", got)
	}
	_, err := p.s.openMigration(ctx, MigrationOpenInput{Host: "source.example.test", Port: 22, Via: ViaWHM, Reason: "Move a website here"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.s.mailMoveBound(1, 2); got != 1 {
		t.Error("nobody confirmed the server's key yet: ", got)
	}
	p.overWHM(t)
	if got := p.s.mailMoveBound(1, 2); got != 2 {
		t.Error("a migration with the WHM login is open: ", got)
	}

	// As much as WHM may say arrives whole, and is read.
	fill := func(raw string) json.RawMessage {
		return json.RawMessage(raw[:len(raw)-1] + `,"x":"` + strings.Repeat("x", cpsource.MaxOutput-len(raw)-len(`,"x":""`)) + `"}`)
	}
	for _, command := range append([]string{oldOwner, oldList}, oldForwardCalls...) {
		p.old.answers[command] = string(fill(p.old.answers[command]))
	}
	if l, err := c.LookMailMove(ctx, p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, p.cpanel()}, "test operator"); err != nil || len(l.Mailboxes) != 5 || len(l.Forwarding.Unread) != 0 {
		t.Errorf("%+v %v", l, err)
	}
	two := &CPanelAnswers{Site: p.cpanel().Site, Mailboxes: p.cpanel().Mailboxes}
	if m, err := c.BringMailboxes(ctx, p.a.ID, MailMoveInput{p.migration, p.a.Revision, []BringMailbox{keep("info")}, two}, "test operator"); err != nil || len(m.Mailboxes) != 1 {
		t.Errorf("%+v %v", m, err)
	}
	// One that carries none is as small as ever.
	long := MailMoveInput{p.migration, p.a.Revision, []BringMailbox{{"desk", 100, "new", strings.Repeat("x", MaxMailMoveRequest)}}, nil}
	if _, err := c.BringMailboxes(ctx, p.a.ID, long, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
	ended, err := p.s.migration(p.migration, true)
	if err != nil {
		t.Fatal(err)
	}
	ended.CreatedAt = ended.CreatedAt.Add(-migrationLifetime)
	if err = p.s.putMigration(ended); err != nil {
		t.Fatal(err)
	}
	if got := p.s.mailMoveBound(1, 2); got != 1 {
		t.Error("its day is over: ", got)
	}
}

// A copy needs nothing of WHM: not while it runs, not after the broker was
// started anew, and not over a later connection.
func TestMailCopyOverWHM(t *testing.T) {
	p := copyFixture(t)
	p.closeMigration()
	p.answers = nil
	p.overWHM(t)
	signedIn := p.answers
	p.answers = nil // the panel was restarted
	if got := p.copied(t); brief(&got) != "done found 7 copied 7 not 0" || !slices.Equal(p.imap.has(), oldLetters) {
		t.Fatalf("%s %s", brief(&got), p.log)
	}
	p.noTool(t)
	p.restart()
	p.old.put(t, "cur/1700000008.M1P1.old:2,", letter("eight"))
	if got := p.copied(t); brief(&got) != "done found 8 copied 8 not 0" {
		t.Error(brief(&got))
	}
	p.noTool(t)
	// The home of a move from before it was kept is what the next look finds;
	// over SSH cPanel is asked anyway.
	p.edit(t, func(r *mailMoveRecord) { r.SourceHome = "" })
	if got := p.copied(t); brief(&got) != "stopped old_mailbox found 8 copied 8 not 0" {
		t.Error(brief(&got))
	}
	over := p.migration
	p.migration = p.connect(t)
	if got := p.copied(t); brief(&got) != "done found 8 copied 8 not 0" {
		t.Error("over SSH: ", brief(&got))
	}
	p.migration, p.answers = over, signedIn
	p.look(t)
	p.answers = nil
	if got := p.copied(t); brief(&got) != "done found 8 copied 8 not 0" {
		t.Error("after a look: ", brief(&got))
	}
	// A record with a home that leads elsewhere is none.
	r, err := p.s.mailMoveOf(p.a.ID, "fixture.test")
	if err != nil || !r.valid() {
		t.Fatal(err)
	}
	for _, home := range []string{"/home/other", "/home/../fixtureacct", "/home/x y/fixtureacct"} {
		if r.SourceHome = home; r.valid() {
			t.Errorf("a home of %s", home)
		}
	}
}

// renamed gives the old server's account another name, and with it another
// home, as WHM does it.
func (p *movePeer) renamed(to string) {
	old := p.old.answers
	p.old.answers = map[string]string{oldOwner: strings.ReplaceAll(old[oldOwner], "fixtureacct", to), oldList: old[oldList]}
	for command, answer := range old {
		if command != oldOwner {
			p.old.answers[strings.ReplaceAll(command, "fixtureacct", to)] = strings.ReplaceAll(answer, "fixtureacct", to)
		}
	}
}

// An account that has another name on the old server since its mailboxes were
// brought: a look finds it, and the copy goes by that from then on. Only a look
// at that server does, and it changes nothing else of what is kept.
func TestLookFindsTheRenamedAccount(t *testing.T) {
	saved := func(p *copyPeer) (out string) {
		_ = p.s.db.View(func(tx *bolt.Tx) error { out = string(tx.Bucket(mailMoveBucket).Get([]byte(p.a.ID))); return nil })
		return out
	}
	fixture := func(via string) (*copyPeer, string) {
		p := copyFixture(t)
		// One that is not finished: a look leaves it as it is, too.
		p.edit(t, func(r *mailMoveRecord) {
			r.Mailboxes = append(r.Mailboxes, mailMoveEntry{Name: "desk", MailID: "q", State: MovedMaking, Password: PasswordOld})
		})
		p.closeMigration()
		p.answers = nil
		if via == ViaWHM {
			p.overWHM(t)
		} else {
			p.migration = p.connect(t)
		}
		return p, saved(p)
	}
	for _, via := range []string{"", ViaWHM} {
		p, before := fixture(via)
		p.look(t)
		if got := saved(p); got != before {
			t.Errorf("a look that finds nothing new changed the record\n%s\n%s", before, got)
		}
		p.renamed("newname")
		if m, err := p.copy(); via == ViaWHM && (err != nil || !strings.HasPrefix(brief(m.Mailboxes[0].Copy), "stopped old_mailbox ")) {
			t.Errorf("%+v %v", m, err)
		}
		if l := p.look(t); l.SourceUser != "newname" {
			t.Fatalf("%+v", l)
		}
		want := strings.NewReplacer(`"source_user":"fixtureacct"`, `"source_user":"newname"`, `"source_home":"/home/fixtureacct"`, `"source_home":"/home/newname"`).Replace(before)
		if got := saved(p); got != want || got == before {
			t.Errorf("via %q\ngot  %s\nwant %s", via, got, want)
		}
		if m, err := p.copy(); err != nil || !strings.HasPrefix(brief(m.Mailboxes[0].Copy), "done ") {
			t.Errorf("%+v %v", m, err)
		}
	}

	for name, change := range map[string]func(p *copyPeer){
		"another old server": func(p *copyPeer) {
			m, err := p.s.migration(p.migration, true)
			if m.Host = "other.example.test"; err != nil || p.s.putMigration(m) != nil {
				t.Fatal(err)
			}
		},
		"no mailbox of the domain": func(p *copyPeer) {
			list := strings.ReplaceAll(oldList, "fixtureacct", "newname")
			p.movePeer.old.answers[list] = strings.ReplaceAll(p.movePeer.old.answers[list], "@fixture.test", "@other.test")
		},
	} {
		p, before := fixture("")
		p.renamed("newname")
		change(p)
		if l := p.look(t); l.SourceUser != "newname" {
			t.Fatalf("%+v", l)
		}
		if got := saved(p); got != before {
			t.Errorf("%s changed the record\n%s\n%s", name, before, got)
		}
	}

	// A look that fails, and one for a website from which nothing was moved.
	p, before := fixture(ViaWHM)
	p.renamed("newname")
	p.movePeer.old.removed = true
	if _, err := p.s.lookMailMove(context.Background(), p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, p.cpanel()}, "test operator"); err == nil || saved(p) != before {
		t.Errorf("%v %s", err, saved(p))
	}
	m := moveFixture(t)
	if m.look(t); m.moved(t) != "" {
		t.Error(m.moved(t))
	}
}

// Nobody's address and nothing else of WHM's answers is kept or told but in
// the look.
func TestWHMsAnswersAreNotKept(t *testing.T) {
	ctx := context.Background()
	p := moveFixture(t)
	log := captureRecoveryLog(t)
	p.forwards("team", "person@a.example", "job", "|/usr/bin/job --key s3cret")
	p.overWHM(t)
	c := p.routes()
	var said []string
	ask := func() {
		_, look := c.LookMailMove(ctx, p.a.ID, MailMoveLookInput{p.migration, p.a.Revision, p.cpanel()}, "test operator")
		_, bring := c.BringMailboxes(ctx, p.a.ID, MailMoveInput{p.migration, p.a.Revision, []BringMailbox{keep("info")}, p.cpanel()}, "test operator")
		for _, err := range []error{look, bring} {
			var failed *MigrationError
			if errors.As(err, &failed) {
				said = append(said, failed.Step, failed.Detail, failed.Output)
			} else if err != nil {
				said = append(said, err.Error())
			}
		}
	}
	ask()
	list := p.old.answers[oldList]
	for _, spoiled := range []string{`"person@a.example s3cret"`, `{"result":{"data":[{"email":"person@a.example s3cret"}]}}`} {
		p.old.answers[oldList] = spoiled
		ask()
	}
	p.old.answers[oldList] = list
	p.old.answers[oldOwner] = `{"data":{"userdata":{"user":"person@a.example s3cret"}}}`
	ask()
	if len(said) < 8 {
		t.Fatalf("%q", said)
	}
	places := map[string][]byte{"an error": []byte(strings.Join(said, "\n")), "the log": log.Bytes(), "a command": []byte(strings.Join(p.old.commands, "\n"))}
	if err := filepath.WalkDir(p.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		places[path], err = os.ReadFile(path)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if state := places[filepath.Join(p.s.opts.StateDir, "hostaccounts.db")]; !bytes.Contains(state, []byte(`"source_home":"/home/fixtureacct"`)) {
		t.Fatal("the search does not reach the broker's state")
	}
	for place, content := range places {
		if bytes.Contains(content, []byte("person@a.example")) || bytes.Contains(content, []byte("s3cret")) {
			t.Errorf("%s holds what WHM said", place)
		}
	}
}
