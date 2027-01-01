//go:build linux

package hostaccounts

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
)

const testSettingsKey = "API_TestSettingsKeyOnlyForTheseTests012345_-"

var settingsObjects = map[string]bool{"VacationResponse": true, "x:MailRule": true, "x:SafeSender": true, "x:BlockedSender": true}

// fakeMailSettings is what Stalwart keeps of each mailbox's settings, by
// account id, and how it answers the second key.
type fakeMailSettings struct {
	scripts map[string]*fakeScript
	// settingsStatus answers the second key's requests, unless 0, and
	// settingsForbidden refuses its calls, as for a role without the rights.
	settingsStatus    int
	settingsForbidden bool
	// exchangeStatus is what it says where Exchange would be: 404, which 0
	// stands for, when that is off.
	exchangeStatus int
	// conflict: another change came between, at the next change of this
	// object. lost: the next change is made, and its answer does not come.
	conflict string
	lost     bool
}

// fakeScript is the script Stalwart keeps for a mailbox's settings. foreign
// says that the mailbox has one of its own, which runs in its place.
type fakeScript struct {
	vacation            map[string]any
	rules, safe, denied map[string]map[string]any
	foreign             bool
}

func (f *fakeStalwart) script(id string) *fakeScript {
	if f.scripts == nil {
		f.scripts = map[string]*fakeScript{}
	}
	if f.scripts[id] == nil {
		none := map[string]any{"id": "singleton", "isEnabled": false, "fromDate": nil, "toDate": nil, "subject": nil, "textBody": nil, "htmlBody": nil}
		f.scripts[id] = &fakeScript{vacation: none, rules: map[string]map[string]any{}, safe: map[string]map[string]any{}, denied: map[string]map[string]any{}}
	}
	return f.scripts[id]
}

func (s *fakeScript) objects(object string) map[string]map[string]any {
	return map[string]map[string]map[string]any{"x:MailRule": s.rules, "x:SafeSender": s.safe, "x:BlockedSender": s.denied}[object]
}

// exchange answers the broker's question whether Exchange is off.
func (f *fakeStalwart) exchange(w http.ResponseWriter, r *http.Request) {
	f.calls = append(f.calls, strings.TrimSpace("exchange "+r.Header.Get("Authorization")))
	w.WriteHeader(cmp.Or(f.exchangeStatus, 404))
}

func (f *fakeStalwart) withSettingsKey(w http.ResponseWriter, r *http.Request) {
	if f.settingsStatus != 0 {
		w.WriteHeader(f.settingsStatus)
		return
	}
	var in struct {
		Using       []string `json:"using"`
		MethodCalls [][]any  `json:"methodCalls"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.MethodCalls) > stalwartCalls {
		w.WriteHeader(400)
		return
	}
	var out [][]any
	for _, call := range in.MethodCalls {
		method, args := call[0].(string), call[1].(map[string]any)
		f.calls = append(f.calls, "settings "+method)
		name, result := f.settingsCall(method, args, in.Using)
		if f.hook != nil {
			if n, r, handled := f.hook(method, args); handled {
				name, result = n, r
			}
		}
		out = append(out, []any{name, result, call[2]})
	}
	if f.lost && strings.HasSuffix(in.MethodCalls[0][0].(string), "/set") {
		f.lost = false
		w.WriteHeader(502)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"methodResponses": out, "sessionState": "1"})
}

// settingsCall answers one call as Stalwart 1.4.0 does for a key that may
// act for every mailbox, in these objects alone.
func (f *fakeStalwart) settingsCall(method string, args map[string]any, using []string) (string, any) {
	object, verb, _ := strings.Cut(method, "/")
	id, _ := args["accountId"].(string)
	switch {
	case object == "VacationResponse" && !slices.Contains(using, "urn:ietf:params:jmap:vacationresponse"):
		return "error", map[string]any{"type": "unknownMethod"}
	case !settingsObjects[object] || verb == "query" || f.settingsForbidden:
		return "error", map[string]any{"type": "forbidden", "description": "a text of Stalwart's own"}
	case !slices.ContainsFunc(f.accounts, func(a *fakeMailObject) bool { return a.id == id }):
		return "error", map[string]any{"type": "accountNotFound"}
	}
	s := f.script(id)
	if verb == "get" {
		list := []map[string]any{}
		if object == "VacationResponse" {
			v := maps.Clone(s.vacation)
			v["isEnabled"] = v["isEnabled"] == true && !s.foreign
			list = append(list, v)
		}
		objects := s.objects(object)
		for _, id := range slices.Sorted(maps.Keys(objects)) {
			item := maps.Clone(objects[id])
			item["id"] = id
			list = append(list, item)
		}
		return method, map[string]any{"accountId": id, "list": list, "notFound": []string{}}
	}
	result := map[string]any{"accountId": id}
	refused := func(list, key, typ string, properties ...string) {
		if result[list] == nil {
			result[list] = map[string]any{}
		}
		result[list].(map[string]any)[key] = map[string]any{"type": typ, "properties": properties, "description": "a text of Stalwart's own"}
	}
	conflict := f.conflict == object
	if conflict {
		f.conflict = ""
	}
	if object == "VacationResponse" {
		patch := args["update"].(map[string]any)["singleton"].(map[string]any)
		subject, _ := patch["subject"].(string)
		text, _ := patch["textBody"].(string)
		switch {
		case conflict:
			refused("notUpdated", "singleton", "forbidden")
			return method, result
		case len(subject) >= 512 || len(text) >= 2048:
			refused("notUpdated", "singleton", "invalidProperties", "textBody")
			return method, result
		}
		maps.Copy(s.vacation, patch)
		result["updated"] = map[string]any{"singleton": nil}
	}
	objects := s.objects(object)
	gone, made := []any{}, map[string]any{}
	destroy, _ := args["destroy"].([]any)
	for _, raw := range destroy {
		key := raw.(string)
		switch {
		case conflict:
			refused("notDestroyed", key, "forbidden")
		case objects[key] == nil:
			refused("notDestroyed", key, "notFound")
		default:
			delete(objects, key)
			gone = append(gone, key)
		}
	}
	create, _ := args["create"].(map[string]any)
	for _, key := range slices.Sorted(maps.Keys(create)) {
		value := create[key].(map[string]any)
		address, _ := value["address"].(string)
		switch {
		case conflict:
			refused("notCreated", key, "forbidden")
		case address != "" && slices.ContainsFunc(slices.Collect(maps.Values(objects)), func(o map[string]any) bool { return o["address"] == address }):
			refused("notCreated", key, "alreadyExists")
		default:
			n := f.id()
			objects[n] = value
			made[key] = map[string]any{"id": n}
		}
	}
	if len(gone) > 0 {
		result["destroyed"] = gone
	}
	if len(made) > 0 {
		result["created"] = made
	}
	// With something to run, Stalwart's own script becomes the active one.
	if s.vacation["isEnabled"] == true || len(s.rules)+len(s.safe)+len(s.denied) > 0 {
		s.foreign = false
	}
	return method, result
}

// settingsTestStore has a mailbox info, and the second key.
func settingsTestStore(t *testing.T) (*store, *fakeStalwart, Account) {
	t.Helper()
	s, f, a := emailTestStore(t)
	enableEmailFixture(t, s, a, 400)
	createBox(t, s, a, "info", 50)
	giveSettingsKey(t, s)
	f.calls = nil
	return s, f, a
}

func giveSettingsKey(t *testing.T, s *store) string {
	t.Helper()
	path := filepath.Join(s.mail.(*stalwartJMAP).dir, "settings.key")
	if err := os.WriteFile(path, []byte(testSettingsKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func settingsOf(t *testing.T, s *store, a Account, name string) MailboxSettings {
	t.Helper()
	m, err := s.mailSettings(context.Background(), a.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func dayFromNow(offset int) string { return time.Now().AddDate(0, 0, offset).Format(replyDay) }

// The panel's client against the broker's routes and a Stalwart, over one
// mailbox's reply and spam handling.
func TestMailSettingsThroughTheRoutes(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	h := handler(s)
	var answers strings.Builder
	c := &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		answers.Write(w.Body.Bytes())
		return w.Result(), nil
	})}}
	m, err := c.MailboxSettings(ctx, a.ID, "info")
	if err != nil || m.Domain != a.Domain || m.Name != "info" || m.Reply != (AutomaticReply{}) || m.Spam.Folder != SpamToJunk || len(m.Spam.Never)+len(m.Spam.Always)+m.Others != 0 || m.Today != dayFromNow(0) || m.Timezone == "" {
		t.Fatalf("%+v %v", m, err)
	}

	on := ReplyInput{a.Revision, m.Version, "info", true, "Closed until spring", "We are closed.\n\nWrite to anna@else.test.", dayFromNow(1), dayFromNow(9)}
	m, err = c.SetReply(ctx, a.ID, on, "test operator")
	if err != nil || m.Reply != (AutomaticReply{true, on.Subject, on.Text, on.FirstDay, on.LastDay}) {
		t.Fatalf("%+v %v", m, err)
	}
	box := f.named("info").id
	from, _ := time.ParseInLocation(replyDay, on.FirstDay, time.Local)
	until, _ := time.ParseInLocation(replyDay, dayFromNow(10), time.Local)
	if v := f.script(box).vacation; v["fromDate"] != from.UTC().Format(time.RFC3339) || v["toDate"] != until.Add(-time.Second).UTC().Format(time.RFC3339) || v["textBody"] != "We are closed.\r\n\r\nWrite to anna@else.test." || v["htmlBody"] != nil {
		t.Fatal(v)
	}
	e, err := c.Email(ctx, a.ID)
	if err != nil || e.SettingsOff || e.RepliesUnread || e.Mailboxes[0].Reply == nil || *e.Mailboxes[0].Reply != (MailboxReply{on.FirstDay, on.LastDay}) {
		t.Fatalf("%+v %v", e, err)
	}

	// The same again changes nothing, and is not journaled.
	calls := len(f.calls)
	on.ExpectedVersion = m.Version
	if again, err := c.SetReply(ctx, a.ID, on, "test operator"); err != nil || again.Version != m.Version || slices.Contains(f.calls[calls:], "settings VacationResponse/set") {
		t.Fatal(again, err, f.calls[calls:])
	}
	// Off keeps the text for the next time.
	m, err = c.SetReply(ctx, a.ID, ReplyInput{ExpectedRevision: a.Revision, ExpectedVersion: m.Version, Name: "info"}, "test operator")
	if err != nil || m.Reply.On || m.Reply.Subject != on.Subject || m.Reply.Text != on.Text {
		t.Fatalf("%+v %v", m, err)
	}
	if e, err = c.Email(ctx, a.ID); err != nil || e.Mailboxes[0].Reply != nil {
		t.Fatalf("%+v %v", e, err)
	}

	spam := SpamInput{a.Revision, m.Version, "info", SpamToInbox, []string{"boss@else.test", "@friends.test"}, []string{"shop@else.test"}}
	m, err = c.SetSpam(ctx, a.ID, spam, "test operator")
	if err != nil || m.Spam.Folder != SpamToInbox || !slices.Equal(m.Spam.Never, []string{"@friends.test", "boss@else.test"}) || !slices.Equal(m.Spam.Always, spam.Always) || m.Others != 0 {
		t.Fatalf("%+v %v", m, err)
	}
	for _, rule := range f.script(box).rules {
		raw, _ := json.Marshal(rule)
		if string(raw) != `{"actions":{"addKeywords":{"$notjunk":true}},"conditions":{"matchAll":{"0":{"@type":"SpamScore","percent":50}}},"isEnabled":true,"name":"`+inboxRule+`"}` {
			t.Fatal(string(raw))
		}
	}
	// A sender moves from one list to the other, one goes, and spam goes to
	// Junk again.
	m, err = c.SetSpam(ctx, a.ID, SpamInput{a.Revision, m.Version, "info", SpamToJunk, []string{}, []string{"boss@else.test", "shop@else.test"}}, "test operator")
	if err != nil || m.Spam.Folder != SpamToJunk || len(m.Spam.Never) != 0 || len(m.Spam.Always) != 2 || len(f.script(box).rules)+len(f.script(box).safe) != 0 {
		t.Fatalf("%+v %v", m, err)
	}
	want := []string{"enabled", "mailbox_created info", "reply_on info", "reply_off info", "spam_set info", "spam_set info"}
	if got := emailActionsOf(t, s, a.ID); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	journal := ""
	s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(emailBucket).ForEach(func(_, v []byte) error { journal += string(v); return nil })
	})
	for _, private := range []string{testSettingsKey, testStalwartKey, "Stalwart's own", on.Subject, "boss@else.test"} {
		if strings.Contains(journal, private) || private != on.Subject && private != "boss@else.test" && strings.Contains(answers.String(), private) {
			t.Fatal("a secret, Stalwart's text or a person's was kept or answered", private)
		}
	}
}

// A subject leaves in ASCII, in words of at most 75 bytes that each hold
// whole letters, and never in more bytes than Stalwart takes.
func TestReplySubjectInTheHead(t *testing.T) {
	for subject, want := range map[string]string{
		"Away: \"back\" on Monday \\ <b>": "Away: \"back\" on Monday \\ <b>",
		"Absent à midi":                   "=?utf-8?B?QWJzZW50IMOgIG1pZGk=?=",
		"a =?utf-8?q?x?= b":               "=?utf-8?B?YSA9P3V0Zi04P3E/eD89IGI=?=",
	} {
		if got := headSubject(subject); got != want || typedSubject(got) != subject {
			t.Error(subject, got)
		}
	}
	// Letters of one to four bytes, from every place in a word.
	for _, letter := range []string{"é", "日", "👋"} {
		for lead := range 46 {
			subject := strings.Repeat("x", lead) + strings.Repeat(letter, maxReplySubject)
			for !validReplySubject(subject) {
				_, size := utf8.DecodeLastRuneInString(subject)
				subject = subject[:len(subject)-size]
			}
			head := headSubject(subject)
			if len(head) >= 512 || typedSubject(head) != subject || strings.ContainsFunc(head, func(c rune) bool { return c < ' ' || c > '~' }) {
				t.Fatal(subject, len(head))
			}
			for _, word := range strings.Split(head, " ") {
				one := typedSubject(word)
				if len(word) > 75 || one == word || !utf8.ValidString(one) || strings.ContainsRune(one, utf8.RuneError) {
					t.Fatal(subject, word)
				}
			}
		}
	}
	// What another program wrote is shown as a mail program shows it.
	for head, want := range map[string]string{"=?iso-8859-1?Q?caf=E9?=": "café", "Parti à midi": "Parti à midi", "=?koi8-r?B?8NLJ18XU?=": "=?koi8-r?B?8NLJ18XU?=", "a =? b": "a =? b"} {
		if got := typedSubject(head); got != want {
			t.Error(head, got)
		}
	}
}

// Whatever is typed is Stalwart's to send as it is: one JSON string for the
// subject and one for the text, and nothing beside them.
func TestReplyTextStaysText(t *testing.T) {
	s, f, a := settingsTestStore(t)
	box := f.named("info").id
	long := strings.Repeat("مرحبا ", 180)
	for name, c := range map[string]struct{ subject, text string }{
		"quotes and backslashes":  {`"; redirect "x@else.test"; #\`, `"}, "isEnabled": false, "x": {"\" \\ \u0022`},
		"a dot on a line":         {"Dots", "one\n.\n..\nQUIT\n"},
		"the end of a Sieve text": {`text:`, "text:\n.\n;\nredirect \"x@else.test\";\nstop;\n"},
		"a header in the text":    {"Subject: x; Bcc: x@else.test", "Bcc: x@else.test\n\nContent-Type: text/html\n--stalwart-vacation--\n"},
		"Sieve variables":         {"${subject} ${1}", "${from} ${envelope.from} ${dollar}{x}"},
		"Arabic":                  {"خارج المكتب حتى ١٢ يناير", long},
		"emoji and tabs":          {"Привет 👋", "\tHej å ä ö\n\t日本語\n"},
		"the longest":             {strings.Repeat("é", maxReplySubject), strings.Repeat("x\n", 682) + "x"},
		"the longest in bytes":    {strings.Repeat("営業中", 32) + "です", "また後で。"},
		"an encoded word":         {"=?utf-8?q?x?= as it is", "=?utf-8?q?x?="},
		"markup":                  {"<script>alert(1)</script>", "<b>bold</b> & </textarea>"},
	} {
		t.Run(name, func(t *testing.T) {
			var sent map[string]any
			f.hook = func(method string, args map[string]any) (string, any, bool) {
				if method == "VacationResponse/set" {
					sent = args
				}
				return "", nil, false
			}
			m, err := s.setReply(context.Background(), a.ID, ReplyInput{ExpectedRevision: a.Revision, ExpectedVersion: settingsOf(t, s, a, "info").Version, Name: "info", On: true, Subject: c.subject, Text: c.text}, "test operator")
			if err != nil || m.Reply != (AutomaticReply{On: true, Subject: c.subject, Text: c.text}) {
				t.Fatalf("%+v %v", m, err)
			}
			if _, err = checkedMailSettings(m, "info"); err != nil {
				t.Fatal(err)
			}
			patch := sent["update"].(map[string]any)["singleton"].(map[string]any)
			if len(sent) != 2 || sent["accountId"] != box || !slices.Equal(slices.Sorted(maps.Keys(patch)), []string{"fromDate", "htmlBody", "isEnabled", "subject", "textBody", "toDate"}) ||
				patch["isEnabled"] != true || typedSubject(patch["subject"].(string)) != c.subject || patch["textBody"] != strings.ReplaceAll(c.text, "\n", "\r\n") {
				t.Fatal(sent)
			}
		})
	}
}

func TestMailSettingsRefuseBadInput(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	version := settingsOf(t, s, a, "info").Version
	f.calls = nil
	good := ReplyInput{a.Revision, version, "info", true, "Away", "Back soon.", "", ""}
	for name, spoil := range map[string]func(*ReplyInput){
		"no subject":                func(in *ReplyInput) { in.Subject = "" },
		"a subject of spaces":       func(in *ReplyInput) { in.Subject = "  " },
		"a second header line":      func(in *ReplyInput) { in.Subject = "Away\r\nBcc: x@else.test" },
		"a long subject":            func(in *ReplyInput) { in.Subject = strings.Repeat("x", maxReplySubject+1) },
		"a subject of many bytes":   func(in *ReplyInput) { in.Subject = strings.Repeat("日", maxReplySubjectBytes/3+1) },
		"no text":                   func(in *ReplyInput) { in.Text = " \n " },
		"a long text":               func(in *ReplyInput) { in.Text = strings.Repeat("x", maxReplyText+1) },
		"lines that make it long":   func(in *ReplyInput) { in.Text = "x" + strings.Repeat("\n", maxReplyText/2+1) },
		"a zero byte":               func(in *ReplyInput) { in.Text = "a\x00b" },
		"a bare carriage return":    func(in *ReplyInput) { in.Text = "a\rb" },
		"an escape":                 func(in *ReplyInput) { in.Text = "a\x1b[31mb" },
		"bytes that are no text":    func(in *ReplyInput) { in.Text = "a\xffb" },
		"a day that is not":         func(in *ReplyInput) { in.LastDay = "2031-02-30" },
		"a moment for a day":        func(in *ReplyInput) { in.FirstDay = "2031-02-01T00:00:00Z" },
		"another century":           func(in *ReplyInput) { in.LastDay = "2131-02-01" },
		"no version":                func(in *ReplyInput) { in.ExpectedVersion = "" },
		"a name with a domain":      func(in *ReplyInput) { in.Name = "info@other.test" },
		"a text with the reply off": func(in *ReplyInput) { in.On = false },
		"no revision":               func(in *ReplyInput) { in.ExpectedRevision = 0 },
	} {
		in := good
		spoil(&in)
		if _, err := s.setReply(ctx, a.ID, in, "test operator"); err != ErrInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	many := func(n int) (out []string) {
		for i := range n {
			out = append(out, fmt.Sprintf("s%d@else.test", i))
		}
		return out
	}
	for name, in := range map[string]SpamInput{
		"another folder":         {a.Revision, version, "info", "Trash", []string{}, []string{}},
		"no list":                {a.Revision, version, "info", SpamToJunk, nil, []string{}},
		"a bare domain":          {a.Revision, version, "info", SpamToJunk, []string{"else.test"}, []string{}},
		"a pattern":              {a.Revision, version, "info", SpamToJunk, []string{"@*.test"}, []string{}},
		"a star for everyone":    {a.Revision, version, "info", SpamToJunk, []string{"*@else.test"}, []string{}},
		"a star for some":        {a.Revision, version, "info", SpamToJunk, []string{}, []string{"news*@else.test"}},
		"capitals":               {a.Revision, version, "info", SpamToJunk, []string{"Boss@else.test"}, []string{}},
		"a quote":                {a.Revision, version, "info", SpamToJunk, []string{}, []string{"a\"b@else.test"}},
		"one sender twice":       {a.Revision, version, "info", SpamToJunk, []string{"a@else.test", "a@else.test"}, []string{}},
		"a sender on both lists": {a.Revision, version, "info", SpamToJunk, []string{"a@else.test"}, []string{"a@else.test"}},
		"too many":               {a.Revision, version, "info", SpamToJunk, many(maxSenders + 1), []string{}},
	} {
		if _, err := s.setSpam(ctx, a.ID, in, "test operator"); err != ErrInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(f.calls) != 0 {
		t.Fatal(f.calls)
	}
	// A reply that would be over before it begins, or is over already. One
	// that ends today is right.
	for _, in := range []ReplyInput{{FirstDay: dayFromNow(5), LastDay: dayFromNow(4)}, {LastDay: dayFromNow(-1)}} {
		in.ExpectedRevision, in.ExpectedVersion, in.Name, in.On, in.Subject, in.Text = a.Revision, version, "info", true, "Away", "Back soon."
		if _, err := s.setReply(ctx, a.ID, in, "test operator"); !errors.Is(err, ErrReplyDays) || !errors.Is(err, ErrInvalid) {
			t.Error(in, err)
		}
	}
	good.FirstDay, good.LastDay = dayFromNow(0), dayFromNow(0)
	m, err := s.setReply(ctx, a.ID, good, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	// Both lists full, each address as long as one may be.
	var never, always []string
	for i := range maxSenders {
		tail := fmt.Sprintf("%03d@%s.%s.%s.test", i, strings.Repeat("a", 60), strings.Repeat("b", 60), strings.Repeat("c", 50))
		never, always = append(never, strings.Repeat("&", 60)+tail), append(always, strings.Repeat("x", 60)+tail)
	}
	in := SpamInput{a.Revision, m.Version, "info", SpamToInbox, never, always}
	h := handler(s)
	c := &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})}}
	if m, err = c.SetSpam(ctx, a.ID, in, "test operator"); err != nil || len(m.Spam.Never) != maxSenders || len(m.Spam.Always) != maxSenders {
		t.Fatal(len(m.Spam.Never), len(m.Spam.Always), err)
	}
}

// Only a mailbox of the account's own domain is ever read or changed.
func TestMailSettingsAreTheWebsitesOwn(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	other, err := s.create(ctx, CreateInput{Username: "otheracct", Domain: "other.test", Reason: "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	enableEmailFixture(t, s, other, 200)
	createBox(t, s, other, "boss", 50)
	setForward(t, s, a, "sales", elsewhere)
	// An account made by hand, without a size, is no mailbox of the panel's.
	f.add(fakeMailObject{name: "byhand", kind: "User", domain: f.domainID(a.Domain)})
	f.calls = nil
	for _, name := range []string{"boss", "sales", "byhand", "nobody"} {
		if _, err := s.mailSettings(ctx, a.ID, name); err != ErrMailboxNotFound {
			t.Error(name, err)
		}
		if _, err := s.setReply(ctx, a.ID, ReplyInput{a.Revision, anyVersion, name, true, "Away", "Back soon.", "", ""}, "test operator"); err != ErrMailboxNotFound {
			t.Error(name, err)
		}
		if _, err := s.setSpam(ctx, a.ID, SpamInput{a.Revision, anyVersion, name, SpamToInbox, []string{}, []string{}}, "test operator"); err != ErrMailboxNotFound {
			t.Error(name, err)
		}
	}
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "settings ") }) {
		t.Fatal("the second key was used", f.calls)
	}
	// Both websites may have a mailbox of one name: each is its own.
	createBox(t, s, other, "info", 50)
	if _, err := s.setReply(ctx, a.ID, ReplyInput{a.Revision, settingsOf(t, s, a, "info").Version, "info", true, "Away", "Back soon.", "", ""}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if settingsOf(t, s, other, "info").Reply.On || !settingsOf(t, s, a, "info").Reply.On {
		t.Fatal("the other website's mailbox answers")
	}
	// Email off, and an account that is not there.
	third, err := s.create(ctx, CreateInput{Username: "thirdacct", Domain: "third.test", Reason: "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.mailSettings(ctx, third.ID, "info"); err != ErrEmailNotHosted {
		t.Fatal(err)
	}
	if _, err := s.mailSettings(ctx, strings.Repeat("0", 32), "info"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestMailSettingsOfASuspendedAccount(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	version := settingsOf(t, s, a, "info").Version
	m, err := s.setReply(ctx, a.ID, ReplyInput{a.Revision, version, "info", true, "Away", "Back soon.", "", ""}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	a, err = s.setState(ctx, a.ID, StateInput{"suspended", a.Revision, "Synthetic"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if !f.named("info").suspended || !settingsOf(t, s, a, "info").Reply.On {
		t.Fatal("a suspend changed the reply")
	}
	if _, err = s.setReply(ctx, a.ID, ReplyInput{ExpectedRevision: a.Revision, ExpectedVersion: m.Version, Name: "info"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err = s.setSpam(ctx, a.ID, SpamInput{a.Revision, m.Version, "info", SpamToInbox, []string{}, []string{}}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

// Without the second key, or with one Stalwart does not take, email works as
// it did and says that the installer must run; the first key is never tried.
func TestMailSettingsWithoutTheirKey(t *testing.T) {
	ctx := context.Background()
	for name, spoil := range map[string]func(f *fakeStalwart, path string){
		"no key":                func(_ *fakeStalwart, path string) { os.Remove(path) },
		"a key it knows not":    func(f *fakeStalwart, _ string) { f.settingsStatus = 401 },
		"a key it does not let": func(f *fakeStalwart, _ string) { f.settingsStatus = 403 },
		"a role without rights": func(f *fakeStalwart, _ string) { f.settingsForbidden = true },
	} {
		t.Run(name, func(t *testing.T) {
			s, f, a := settingsTestStore(t)
			spoil(f, filepath.Join(s.mail.(*stalwartJMAP).dir, "settings.key"))
			e, err := s.email(ctx, a.ID)
			if err != nil || !e.SettingsOff || e.RepliesUnread || len(e.Mailboxes) != 1 {
				t.Fatalf("%+v %v", e, err)
			}
			if _, err = checkedEmail(e, a.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = s.mailSettings(ctx, a.ID, "info"); err != ErrMailSettingsOff {
				t.Fatal(err)
			}
			if _, err = s.setReply(ctx, a.ID, ReplyInput{a.Revision, anyVersion, "info", true, "Away", "Back soon.", "", ""}, "test operator"); err != ErrMailSettingsOff {
				t.Fatal(err)
			}
			if _, err = s.setMailboxQuota(ctx, a.ID, MailboxQuotaInput{a.Revision, "info", 60}, "test operator"); err != nil {
				t.Fatal(err)
			}
			if slices.ContainsFunc(f.calls, func(c string) bool { object, _, _ := strings.Cut(c, "/"); return settingsObjects[object] }) {
				t.Fatal("the first key was tried", f.calls)
			}
		})
	}
	// Each key is sent for its own calls only.
	s, f, a := settingsTestStore(t)
	if _, err := s.setReply(ctx, a.ID, ReplyInput{a.Revision, settingsOf(t, s, a, "info").Version, "info", true, "Away", "Back soon.", "", ""}, "test operator"); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		method, second := strings.CutPrefix(c, "settings ")
		if object, _, _ := strings.Cut(method, "/"); settingsObjects[object] != second {
			t.Error(c)
		}
	}
	// A first key that is refused is not replaced by the second.
	os.Remove(filepath.Join(s.mail.(*stalwartJMAP).dir, "api.key"))
	f.calls = nil
	if _, err := s.mailSettings(ctx, a.ID, "info"); err != ErrEmailOff || len(f.calls) != 0 {
		t.Fatal(err, f.calls)
	}
}

// Exchange would let the second key into every mailbox, so the broker looks
// for it before each use, without the key, and uses the key only when it is
// told that there is none.
func TestMailSettingsOnlyWhileExchangeIsOff(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	version := settingsOf(t, s, a, "info").Version
	reply := ReplyInput{a.Revision, version, "info", true, "Away", "Back soon.", "", ""}
	spam := SpamInput{a.Revision, version, "info", SpamToInbox, []string{"boss@else.test"}, []string{}}
	for _, c := range []struct {
		status int
		want   error
	}{{200, ErrExchangeOn}, {401, ErrExchangeOn}, {302, ErrExchangeOn}, {400, ErrExchangeOn}, {429, ErrUnavailable}, {500, ErrUnavailable}, {503, ErrUnavailable}} {
		f.exchangeStatus, f.calls = c.status, nil
		if _, err := s.mailSettings(ctx, a.ID, "info"); err != c.want {
			t.Error(c.status, "read", err)
		}
		if _, err := s.setReply(ctx, a.ID, reply, "test operator"); err != c.want {
			t.Error(c.status, "reply", err)
		}
		if _, err := s.setSpam(ctx, a.ID, spam, "test operator"); err != c.want {
			t.Error(c.status, "spam", err)
		}
		// The page still has everything else about email.
		e, err := s.email(ctx, a.ID)
		if err != nil || e.SettingsOff || !e.RepliesUnread || len(e.Mailboxes) != 1 {
			t.Errorf("%d: %+v %v", c.status, e, err)
		}
		if _, err = s.setMailboxQuota(ctx, a.ID, MailboxQuotaInput{a.Revision, "info", uint32(c.status) / 2}, "test operator"); err != nil {
			t.Error(c.status, err)
		}
		if slices.ContainsFunc(f.calls, func(call string) bool { return strings.HasPrefix(call, "settings ") }) || !slices.Contains(f.calls, "exchange") {
			t.Errorf("%d: the key was used, or sent along with the question: %v", c.status, f.calls)
		}
	}
	if slices.ContainsFunc(emailActionsOf(t, s, a.ID), func(action string) bool {
		return strings.HasPrefix(action, "reply") || strings.HasPrefix(action, "spam")
	}) {
		t.Error(emailActionsOf(t, s, a.ID))
	}
	// Off again, all is as before, and every request was asked for first.
	f.exchangeStatus, f.calls = 0, nil
	m, err := s.setReply(ctx, a.ID, reply, "test operator")
	if err != nil || !m.Reply.On {
		t.Fatal(m, err)
	}
	for i, call := range f.calls {
		if strings.HasPrefix(call, "settings VacationResponse/") && f.calls[i-1] != "exchange" {
			t.Fatal("not asked before this request", i, f.calls)
		}
	}
	// It is turned on between the read and the change: a refusal, with
	// nothing changed.
	reply.ExpectedVersion, reply.Text = m.Version, "Back later."
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		if method == "x:BlockedSender/get" {
			f.exchangeStatus = 401
		}
		return "", nil, false
	}
	if _, err = s.setReply(ctx, a.ID, reply, "test operator"); err != ErrExchangeOn || f.script(f.named("info").id).vacation["textBody"] != "Back soon." {
		t.Fatal(err)
	}
	f.hook = nil
	if got := emailActionsOf(t, s, a.ID); got[len(got)-1] != "refused info" {
		t.Error(got)
	}
	// The panel's client knows the refusal by its name.
	h := handler(s)
	c := &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})}}
	if _, err = c.MailboxSettings(ctx, a.ID, "info"); !errors.Is(err, ErrExchangeOn) || !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	// No answer at all.
	stopped := &stalwartJMAP{"127.0.0.1:1", s.mail.(*stalwartJMAP).dir, s.mail.(*stalwartJMAP).owner}
	if _, err = stopped.MailSettings(ctx, "a"); err != ErrUnavailable {
		t.Fatal(err)
	}
}

// A key file that is not root's alone is not read, and a Stalwart that
// falls silent between two answers does not take the page with it.
func TestMailSettingsNotReadJustNow(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	path := filepath.Join(s.mail.(*stalwartJMAP).dir, "settings.key")
	check := func(label string) {
		t.Helper()
		e, err := s.email(ctx, a.ID)
		if err != nil || e.SettingsOff || !e.RepliesUnread || len(e.Mailboxes) != 1 || e.Mailboxes[0].Reply != nil {
			t.Fatalf("%s: %+v %v", label, e, err)
		}
		if _, err = checkedEmail(e, a.ID); err != nil {
			t.Fatal(label, err)
		}
		if _, err = s.mailSettings(ctx, a.ID, "info"); err != ErrUnavailable {
			t.Fatal(label, err)
		}
	}
	os.Chmod(path, 0o640)
	check("a key others can read")
	os.Chmod(path, 0o600)
	f.settingsStatus = 503
	check("no answer")
}

func TestMailSettingsTakeOnlyTheExpectedAnswers(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	box, version := f.named("info").id, settingsOf(t, s, a, "info").Version
	on := ReplyInput{a.Revision, version, "info", true, "Away", "Back soon.", "", ""}
	vacation := map[string]any{"id": "singleton", "isEnabled": false}
	for label, c := range map[string]struct {
		method string
		answer any
	}{
		"another mailbox's reply":  {"VacationResponse/get", map[string]any{"accountId": "o999", "list": []any{vacation}}},
		"no reply":                 {"VacationResponse/get", map[string]any{"accountId": box, "list": []any{}}},
		"a reply that is no state": {"VacationResponse/get", map[string]any{"accountId": box, "list": []any{map[string]any{"id": "singleton"}}}},
		"a date that is none":      {"VacationResponse/get", map[string]any{"accountId": box, "list": []any{map[string]any{"id": "singleton", "isEnabled": true, "toDate": "soon"}}}},
		"rules without a list":     {"x:MailRule/get", map[string]any{"accountId": box}},
		"a rule without an id":     {"x:MailRule/get", map[string]any{"accountId": box, "list": []any{map[string]any{"name": inboxRule}}}},
		"a sender without an id":   {"x:SafeSender/get", map[string]any{"accountId": box, "list": []any{map[string]any{"address": "a@else.test"}}}},
		"a sender with no address": {"x:BlockedSender/get", map[string]any{"accountId": box, "list": []any{map[string]any{"id": "a"}}}},
	} {
		f.hook = func(method string, _ map[string]any) (string, any, bool) { return method, c.answer, method == c.method }
		if _, err := s.mailSettings(ctx, a.ID, "info"); err != ErrUnavailable {
			t.Errorf("%s: %v", label, err)
		}
		if _, err := s.setReply(ctx, a.ID, on, "test operator"); err != ErrUnavailable {
			t.Errorf("%s, a change: %v", label, err)
		}
	}
	if slices.Contains(f.calls, "settings VacationResponse/set") {
		t.Fatal("changed without a good read")
	}
	// A change whose answer says nothing of it, or is another mailbox's.
	for label, answer := range map[string]any{
		"nothing updated": map[string]any{"accountId": box},
		"another's":       map[string]any{"accountId": "o999", "updated": map[string]any{"singleton": nil}},
		"refused":         map[string]any{"accountId": box, "notUpdated": map[string]any{"singleton": map[string]any{"type": "invalidProperties"}}},
	} {
		f.hook = func(method string, _ map[string]any) (string, any, bool) {
			return method, answer, method == "VacationResponse/set"
		}
		in := on
		f.scripts = nil
		if _, err := s.setReply(ctx, a.ID, in, "test operator"); err != ErrUnavailable {
			t.Errorf("%s: %v", label, err)
		}
		if got := emailActionsOf(t, s, a.ID); got[len(got)-1] != "failed info" {
			t.Errorf("%s: %v", label, got)
		}
	}
	// Stalwart says yes, and the reply is not in effect: no word of success.
	f.scripts = nil
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		if method == "VacationResponse/set" {
			f.script(box).foreign = true
		}
		return "", nil, false
	}
	if _, err := s.setReply(ctx, a.ID, on, "test operator"); err != ErrUnavailable {
		t.Fatal(err)
	}
}

// A script the mailbox's owner made runs in the place of Stalwart's: the
// reply is then read as off. Turning it on makes Stalwart's the active one.
func TestMailSettingsBesideAnotherScript(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	box := f.named("info").id
	in := ReplyInput{a.Revision, settingsOf(t, s, a, "info").Version, "info", true, "Away", "Back soon.", "", ""}
	if _, err := s.setReply(ctx, a.ID, in, "test operator"); err != nil {
		t.Fatal(err)
	}
	f.script(box).foreign = true
	m := settingsOf(t, s, a, "info")
	e, err := s.email(ctx, a.ID)
	if err != nil || m.Reply.On || m.Reply.Text != in.Text || e.Mailboxes[0].Reply != nil {
		t.Fatalf("%+v %+v %v", m, e, err)
	}
	in.ExpectedVersion = m.Version
	if m, err = s.setReply(ctx, a.ID, in, "test operator"); err != nil || !m.Reply.On || f.script(box).foreign {
		t.Fatal(m, err)
	}
}

// Another change that came between is a refusal that changed nothing; an
// answer that is lost is not.
func TestMailSettingsChangedMeanwhile(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	version := settingsOf(t, s, a, "info").Version
	on := ReplyInput{a.Revision, version, "info", true, "Away", "Back soon.", "", ""}
	last := func() string { got := emailActionsOf(t, s, a.ID); return got[len(got)-1] }

	f.conflict = "VacationResponse"
	if _, err := s.setReply(ctx, a.ID, on, "test operator"); err != ErrEmailStale || last() != "refused info" {
		t.Fatal(err, last())
	}
	spam := SpamInput{a.Revision, version, "info", SpamToInbox, []string{"a@else.test"}, []string{}}
	f.conflict = "x:SafeSender"
	if _, err := s.setSpam(ctx, a.ID, spam, "test operator"); err != ErrEmailStale || last() != "refused info" {
		t.Fatal(err, last())
	}
	// The senders were written and the rule was not: that is no refusal, and
	// the same change asked again makes the rest.
	f.conflict = "x:MailRule"
	if _, err := s.setSpam(ctx, a.ID, spam, "test operator"); err != ErrUnavailable || last() != "failed info" {
		t.Fatal(err, last())
	}
	if _, err := s.setSpam(ctx, a.ID, spam, "test operator"); err != ErrEmailStale {
		t.Fatal(err)
	}
	m := settingsOf(t, s, a, "info")
	if !slices.Equal(m.Spam.Never, spam.Never) || m.Spam.Folder != SpamToJunk {
		t.Fatal(m)
	}
	spam.ExpectedVersion = m.Version
	m, err := s.setSpam(ctx, a.ID, spam, "test operator")
	if err != nil || m.Spam.Folder != SpamToInbox {
		t.Fatal(m, err)
	}
	// The page's version is an older one.
	if _, err = s.setReply(ctx, a.ID, on, "test operator"); err != ErrEmailStale {
		t.Fatal(err)
	}
	on.ExpectedVersion, f.lost = m.Version, true
	if _, err = s.setReply(ctx, a.ID, on, "test operator"); err != ErrUnavailable || last() != "failed info" {
		t.Fatal(err, last())
	}
	if !settingsOf(t, s, a, "info").Reply.On {
		t.Fatal("the next read does not show what was made")
	}
}

// Rules and senders this panel did not make are counted and stay, whatever
// is changed; a rule of ours that someone changed is made anew.
func TestMailSettingsKeepWhatOthersMade(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	script := f.script(f.named("info").id)
	script.rules["r1"] = map[string]any{"name": "Mine", "isEnabled": true, "actions": map[string]any{"moveTo": map[string]any{"c": true}}}
	script.rules["r2"] = map[string]any{"name": inboxRule, "isEnabled": false}
	script.safe["s1"] = map[string]any{"address": "ann@bücher.test"}
	for i := range maxSenders + 2 {
		script.denied[fmt.Sprintf("b%d", i)] = map[string]any{"address": fmt.Sprintf("x%03d@else.test", i)}
	}
	m := settingsOf(t, s, a, "info")
	if m.Others != 4 || m.Spam.Folder != SpamToJunk || len(m.Spam.Never) != 0 || len(m.Spam.Always) != maxSenders {
		t.Fatalf("%+v", m)
	}
	if _, err := checkedMailSettings(m, "info"); err != nil {
		t.Fatal(err)
	}
	m, err := s.setSpam(ctx, a.ID, SpamInput{a.Revision, m.Version, "info", SpamToInbox, []string{"a@else.test"}, m.Spam.Always}, "test operator")
	if err != nil || m.Others != 4 || m.Spam.Folder != SpamToInbox {
		t.Fatalf("%+v %v", m, err)
	}
	if script.rules["r1"] == nil || script.rules["r2"] != nil || len(script.rules) != 2 || script.safe["s1"] == nil || len(script.denied) != maxSenders+2 {
		t.Fatal(script.rules, script.safe, len(script.denied))
	}
}

// More mailboxes than one request may name.
func TestRepliesOfManyMailboxes(t *testing.T) {
	ctx := context.Background()
	s, f, a := settingsTestStore(t)
	domain := f.domainID(a.Domain)
	for i := range maxMailboxes - 1 {
		box := f.add(fakeMailObject{name: fmt.Sprintf("m%02d", i), kind: "User", domain: domain, quota: 50 << 20})
		if i%10 == 3 {
			f.script(box.id).vacation["isEnabled"] = true
		}
	}
	f.script(f.named("m13").id).vacation["toDate"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	e, err := s.email(ctx, a.ID)
	if err != nil || len(e.Mailboxes) != maxMailboxes || e.RepliesUnread || e.SettingsOff {
		t.Fatal(len(e.Mailboxes), err)
	}
	var on []string
	for _, m := range e.Mailboxes {
		if m.Reply != nil {
			on = append(on, m.Name)
		}
	}
	if !slices.Equal(on, []string{"m03", "m23", "m33", "m43", "m53", "m63", "m73", "m83", "m93"}) {
		t.Fatal(on)
	}
}

func TestReplyTimes(t *testing.T) {
	for _, c := range []struct{ zone, first, last, from, to string }{
		{"UTC", "2027-01-05", "2027-01-12", "2027-01-05T00:00:00Z", "2027-01-12T23:59:59Z"},
		{"Europe/Berlin", "2027-03-27", "2027-03-28", "2027-03-26T23:00:00Z", "2027-03-28T21:59:59Z"},
		{"Asia/Kolkata", "", "2027-01-12", "", "2027-01-12T18:29:59Z"},
		{"Pacific/Kiritimati", "2027-01-05", "", "2027-01-04T10:00:00Z", ""},
		// The clocks go forward at midnight: the day begins at 1:00.
		{"America/Santiago", "2026-09-06", "2026-09-06", "2026-09-06T04:00:00Z", "2026-09-07T02:59:59Z"},
		{"America/Santiago", "", "2026-09-05", "", "2026-09-06T03:59:59Z"},
	} {
		zone, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Skip(err)
		}
		from, to := replyTimes(c.first, c.last, zone)
		for _, m := range []struct {
			got  time.Time
			want string
		}{{from, c.from}, {to, c.to}} {
			if got := m.got.Format(time.RFC3339); m.want == "" && !m.got.IsZero() || m.want != "" && got != m.want {
				t.Errorf("%+v: %s, want %s", c, got, m.want)
			}
		}
		if dayOf(from, zone) != c.first || dayOf(to, zone) != c.last {
			t.Errorf("%+v: read back as %s to %s", c, dayOf(from, zone), dayOf(to, zone))
		}
	}
}

func TestMailSettingsRoutesTakeOnlyTheirForm(t *testing.T) {
	s, f, a := settingsTestStore(t)
	base := "/v1/accounts/" + a.ID + "/email"
	for name, request := range map[string]struct{ method, path, body string }{
		"a domain in the input": {"POST", base + "/reply-set", `{"input":{"expected_revision":1,"expected_version":"` + anyVersion + `","name":"info","on":false,"domain":"other.test"},"actor":"x"}`},
		"no actor":              {"POST", base + "/reply-set", `{"input":{"expected_revision":1,"expected_version":"` + anyVersion + `","name":"info","on":false}}`},
		"a script":              {"POST", base + "/spam-set", `{"input":{"expected_revision":1,"expected_version":"` + anyVersion + `","name":"info","folder":"junk","never":[],"always":[],"script":"keep;"},"actor":"x"}`},
		"no lists":              {"POST", base + "/spam-set", `{"input":{"expected_revision":1,"expected_version":"` + anyVersion + `","name":"info","folder":"junk"},"actor":"x"}`},
		"a key twice":           {"POST", base + "/reply-set", `{"input":{"expected_revision":1,"expected_version":"` + anyVersion + `","name":"info","name":"boss","on":false},"actor":"x"}`},
		"a read by POST":        {"POST", base + "/mailbox-settings/info", `{}`},
		"a change by GET":       {"GET", base + "/reply-set", ""},
		"a name of dots":        {"GET", base + "/mailbox-settings/..", ""},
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
