package api

import (
	"bytes"
	"context"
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

	"sifruno/internal/hostaccounts"
)

// mailSettings is what the emailBroker holds of one mailbox, info: the
// answer of every settings operation, and the inputs they came with.
func (b *emailBroker) mailSettings(call string, name string) (hostaccounts.MailboxSettings, error) {
	if _, err := b.reply(call); err != nil {
		return hostaccounts.MailboxSettings{}, err
	}
	if name != "info" {
		return hostaccounts.MailboxSettings{}, hostaccounts.ErrMailboxNotFound
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.settings, nil
}

func (b *emailBroker) MailboxSettings(_ context.Context, id, name string) (hostaccounts.MailboxSettings, error) {
	return b.mailSettings("settings "+id+" "+name, name)
}

func (b *emailBroker) SetReply(_ context.Context, id string, in hostaccounts.ReplyInput, actor string) (hostaccounts.MailboxSettings, error) {
	b.mu.Lock()
	b.replies = append(b.replies, in)
	b.mu.Unlock()
	return b.mailSettings(fmt.Sprintf("reply %s rev=%d version=%s on=%v actor=%s", id, in.ExpectedRevision, in.ExpectedVersion, in.On, actor), in.Name)
}

func (b *emailBroker) SetSpam(_ context.Context, id string, in hostaccounts.SpamInput, actor string) (hostaccounts.MailboxSettings, error) {
	b.mu.Lock()
	b.spam = append(b.spam, in)
	b.mu.Unlock()
	return b.mailSettings(fmt.Sprintf("spam %s rev=%d version=%s folder=%s actor=%s", id, in.ExpectedRevision, in.ExpectedVersion, in.Folder, actor), in.Name)
}

func settingsFixture(t *testing.T) (siteFixture, *emailBroker, Website) {
	t.Helper()
	f, b, site := emailFixture(t)
	b.settings = hostaccounts.MailboxSettings{Domain: "example.com", Name: "info",
		Reply: hostaccounts.AutomaticReply{On: true, Subject: "Away", Text: "Back on Monday.\nAnna", LastDay: "2027-01-12"},
		Spam:  hostaccounts.SpamHandling{Folder: "junk", Never: []string{"@partner.test"}, Always: []string{}},
		Today: "2027-01-01", Timezone: "Europe/Berlin", Version: "v1"}
	return f, b, site
}

// jsonBody is a request with the site's revision and version v1 in it.
func jsonBody(t *testing.T, site Website, fields map[string]any) string {
	t.Helper()
	all := map[string]any{"expected_revision": site.Revision, "expected_version": "v1", "name": "info"}
	for k, v := range fields {
		if v == nil {
			delete(all, k)
		} else {
			all[k] = v
		}
	}
	raw, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestWebsiteMailboxSettings(t *testing.T) {
	f, b, site := settingsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	read := func(w *httptest.ResponseRecorder) WebsiteMailboxSettings {
		t.Helper()
		var got WebsiteMailboxSettings
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return got
	}
	same := func(got WebsiteMailboxSettings) bool {
		return got.AccountID == site.AccountID && got.Revision == site.Revision && got.Domain == "example.com" && got.Name == "info" && got.Reply == b.settings.Reply &&
			got.Spam.Folder == "junk" && slices.Equal(got.Spam.Never, b.settings.Spam.Never) && got.Spam.Always != nil && got.Today == "2027-01-01" && got.Timezone == "Europe/Berlin" && got.Version == "v1"
	}
	if got := read(websiteRequest(f.handler, "GET", sitePath(site, "email/mailboxes/info/settings"), nil, cookie, "")); !same(got) {
		t.Fatalf("%+v", got)
	}
	// What a person typed goes on as it is, each text in its own field: no
	// quote, line, dot or "text:" in one ends it.
	hostile := "\"; redirect \"x@evil.test\"; \n.\n..\ntext:\n.\n;\nSubject: other\n\n{\"on\":false}\n\\\" \U0001F334 \u0645\u0631\u062d\u0628\u0627\tend"
	got := read(websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/reply"),
		jsonBody(t, site, map[string]any{"on": true, "subject": `Away "until" \Monday`, "text": strings.ReplaceAll(hostile, "\n", "\r\n"), "first_day": "2027-01-02", "last_day": "2027-01-12"}), cookie, csrf))
	want := hostaccounts.ReplyInput{ExpectedRevision: site.Revision, ExpectedVersion: "v1", Name: "info", On: true, Subject: `Away "until" \Monday`, Text: hostile, FirstDay: "2027-01-02", LastDay: "2027-01-12"}
	if !same(got) || len(b.replies) != 1 || b.replies[0] != want {
		t.Fatalf("%+v %+v", got, b.replies)
	}
	read(websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/reply"), jsonBody(t, site, map[string]any{"on": false}), cookie, csrf))
	if b.replies[1] != (hostaccounts.ReplyInput{ExpectedRevision: site.Revision, ExpectedVersion: "v1", Name: "info"}) {
		t.Fatalf("%+v", b.replies[1])
	}
	read(websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/spam"), jsonBody(t, site, map[string]any{"folder": "inbox", "never": []string{"a@b.test", "@c.test"}, "always": []string{}}), cookie, csrf))
	if in := b.spam[0]; in.Folder != "inbox" || in.Name != "info" || in.ExpectedVersion != "v1" || !slices.Equal(in.Never, []string{"a@b.test", "@c.test"}) || in.Always == nil || len(in.Always) != 0 {
		t.Fatalf("%+v", in)
	}
	if last := b.asked[len(b.asked)-1]; last != fmt.Sprintf("spam %s rev=%d version=v1 folder=inbox actor=local-operator", site.AccountID, site.Revision) {
		t.Fatal(last)
	}
	// The list says which mailboxes reply, and when that could not be read.
	b.email.Mailboxes[0].Reply = &hostaccounts.MailboxReply{Until: "2027-01-12"}
	b.email.RepliesUnread, b.email.SettingsOff = true, true
	if got := readEmail(t, websiteRequest(f.handler, "GET", sitePath(site, "email"), nil, cookie, "")); got.Mailboxes[0].Reply == nil || got.Mailboxes[0].Reply.Until != "2027-01-12" || !got.RepliesUnread || !got.SettingsOff {
		t.Fatalf("%+v", got)
	}
}

func TestWebsiteMailboxSettingsTakeOnlyTheirForm(t *testing.T) {
	f, b, site := settingsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	many := make([]string, 400)
	for i := range many {
		many[i] = strings.Repeat("a", 200) + fmt.Sprint(i) + "@example.com"
	}
	for name, c := range map[string]struct {
		action string
		fields map[string]any
		code   int
	}{
		"no switch":         {"reply", map[string]any{"subject": "Away", "text": "Back soon"}, 422},
		"a switch in words": {"reply", map[string]any{"on": "true", "subject": "Away", "text": "Back soon"}, 422},
		"no version":        {"reply", map[string]any{"on": false, "expected_version": nil}, 422},
		"a stale page":      {"reply", map[string]any{"on": false, "expected_revision": site.Revision + 1}, 409},
		"no revision":       {"reply", map[string]any{"on": false, "expected_revision": nil}, 422},
		"another field":     {"reply", map[string]any{"on": false, "redirect": "x@evil.test"}, 422},
		"a text in parts":   {"reply", map[string]any{"on": true, "subject": "Away", "text": []string{"Back", "soon"}}, 422},
		"a day as a number": {"reply", map[string]any{"on": true, "subject": "Away", "text": "Back soon", "last_day": 20270112}, 422},
		"a text too long":   {"reply", map[string]any{"on": true, "subject": "Away", "text": strings.Repeat("x", maxMailboxReplyBody)}, 413},
		"one list only":     {"spam", map[string]any{"folder": "junk", "never": []string{}}, 422},
		"a list of lists":   {"spam", map[string]any{"folder": "junk", "never": [][]string{{"a@b.test"}}, "always": []string{}}, 422},
		"no version, spam":  {"spam", map[string]any{"folder": "junk", "never": []string{}, "always": []string{}, "expected_version": nil}, 422},
		"lists too long":    {"spam", map[string]any{"folder": "junk", "never": many, "always": []string{}}, 413},
	} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/"+c.action), jsonBody(t, site, c.fields), cookie, csrf); w.Code != c.code || len(b.asked) != 0 {
			t.Errorf("%s: %d %s %q", name, w.Code, w.Body.String(), b.asked)
		}
	}
	// The longest the helper takes does arrive, each letter as an escape.
	text := strings.Repeat("\u0645", 1023)
	escaped := strings.ReplaceAll(jsonBody(t, site, map[string]any{"on": true, "subject": strings.Repeat("\u0645", 120), "text": text}), "\u0645", `\u0645`)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/reply"), escaped, cookie, csrf); w.Code != 200 || b.replies[0].Text != text {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/spam"), jsonBody(t, site, map[string]any{"folder": "junk", "never": many[:100], "always": many[100:200]}), cookie, csrf); w.Code != 200 || len(b.spam[0].Always) != 100 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestWebsiteMailboxSettingsRefusals(t *testing.T) {
	f, b, site := settingsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	on := jsonBody(t, site, map[string]any{"on": true, "subject": "Away", "text": "Back soon"})
	spam := jsonBody(t, site, map[string]any{"folder": "junk", "never": []string{}, "always": []string{}})
	for _, c := range []struct {
		action string
		err    error
		code   int
		says   string
	}{
		{"read", hostaccounts.ErrMailboxNotFound, 404, emailNoBoxToRead},
		{"read", hostaccounts.ErrInvalid, 404, emailNoBoxToRead},
		{"read", hostaccounts.ErrUnavailable, 503, emailNoBoxAnswer},
		{"read", hostaccounts.ErrMailSettingsOff, 409, emailSettingsOff},
		{"read", hostaccounts.ErrExchangeOn, 409, emailExchangeOn},
		{"read", hostaccounts.ErrEmailNotHosted, 409, emailNotHosted},
		{"read", hostaccounts.ErrEmailOff, 409, emailOff},
		// A forwarder, too, is no mailbox.
		{"reply", hostaccounts.ErrMailboxNotFound, 409, emailNoMailbox},
		{"reply", hostaccounts.ErrMailSettingsOff, 409, emailSettingsOff},
		{"reply", hostaccounts.ErrExchangeOn, 409, emailExchangeOn},
		{"reply", hostaccounts.ErrEmailStale, 409, emailSettingsStale},
		{"reply", hostaccounts.ErrReplyDays, 422, emailReplyDays},
		{"reply", hostaccounts.ErrInvalid, 422, emailBadReply},
		{"reply", hostaccounts.ErrConflict, 409, emailStale},
		// The change may have been made: the answer was lost, or was none
		// that the helper knows.
		{"reply", hostaccounts.ErrUnavailable, 503, emailNotConfirmed},
		{"reply", context.DeadlineExceeded, 503, emailNotConfirmed},
		{"spam", hostaccounts.ErrInvalid, 422, emailBadSpam},
		{"spam", hostaccounts.ErrExchangeOn, 409, emailExchangeOn},
		{"spam", hostaccounts.ErrEmailStale, 409, emailSettingsStale},
		{"spam", hostaccounts.ErrUnavailable, 503, emailNotConfirmed},
		{"spam", hostaccounts.ErrRecovery, 503, websiteRecovery},
	} {
		b.err = c.err
		var w *httptest.ResponseRecorder
		switch c.action {
		case "read":
			w = websiteRequest(f.handler, "GET", sitePath(site, "email/mailboxes/info/settings"), nil, cookie, "")
		case "reply":
			w = websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/reply"), on, cookie, csrf)
		default:
			w = websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/spam"), spam, cookie, csrf)
		}
		if w.Code != c.code || problemDetail(t, w) != c.says {
			t.Errorf("%s %v: %d %s", c.action, c.err, w.Code, w.Body.String())
		}
	}
	b.err = nil
	if w := websiteRequest(f.handler, "GET", sitePath(site, "email/mailboxes/sales/settings"), nil, cookie, ""); w.Code != 404 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestWebsiteMailboxSettingsAreForWhoManagesItsMailboxes(t *testing.T) {
	f, b, site := settingsFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	bodies := map[string]string{"reply": jsonBody(t, site, map[string]any{"on": false}), "spam": jsonBody(t, site, map[string]any{"folder": "junk", "never": []string{}, "always": []string{}})}
	other := "/api/v1/websites/sites/" + strings.Repeat("a", 32) + "/email/mailboxes/"
	if w := websiteRequest(f.handler, "GET", other+"info/settings", nil, cookie, ""); w.Code != 404 || len(b.asked) != 0 {
		t.Fatalf("another website's: %d %s %q", w.Code, w.Body.String(), b.asked)
	}
	for action, body := range bodies {
		if w := websiteRequest(f.handler, "POST", other+action, body, cookie, csrf); w.Code != 404 || len(b.asked) != 0 {
			t.Fatalf("another website's %s: %d %s", action, w.Code, w.Body.String())
		}
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/"+action), body, cookie, ""); w.Code != 403 || len(b.asked) != 0 {
			t.Fatalf("%s without CSRF: %d %s", action, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(f.handler, "GET", sitePath(site, "email/mailboxes/info/settings"), nil, cookie, ""); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	for action, body := range bodies {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/"+action), body, cookie, csrf); w.Code != 200 || !strings.HasSuffix(b.asked[len(b.asked)-1], "actor=customer:alice") {
			t.Fatalf("%s: %d %s %q", action, w.Code, w.Body.String(), b.asked)
		}
	}
	asked := len(b.asked)
	if w := websiteRequest(f.handler, "GET", sitePath(site, "email/mailboxes/info/settings"), nil, nil, ""); w.Code != 401 {
		t.Fatalf("signed out: %d", w.Code)
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+sitePath(site, "email/mailboxes/info/settings"), nil)
	r.Header.Set("Authorization", "Bearer anything")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 || len(b.asked) != asked {
		t.Fatalf("a token: %d %s", w.Code, w.Body.String())
	}
	// A suspended website's are read only, for the admin too.
	b.sitesBroker.mu.Lock()
	b.sitesBroker.accounts[0].State = "suspended"
	b.sitesBroker.mu.Unlock()
	if w := websiteRequest(f.handler, "GET", sitePath(site, "email/mailboxes/info/settings"), nil, adminCookie, ""); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	asked = len(b.asked)
	for action, body := range bodies {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/"+action), body, adminCookie, adminCSRF); w.Code != 409 || problemDetail(t, w) != emailNotLive || len(b.asked) != asked {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
		}
	}
}

// What a reply says is the mailbox's own: it is in no log line, error or
// activity entry.
func TestWebsiteMailboxReplyStaysOutOfTheRecords(t *testing.T) {
	dir := filepath.Join(realTempDir(t), "activity")
	store := openActivity(t, dir)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old); log.SetOutput(os.Stderr) })
	f, b, site := emailFixtureWith(t, store)
	b.settings = hostaccounts.MailboxSettings{Name: "info", Version: "v2"}
	cookie, csrf := websiteSignIn(t, f)
	body := jsonBody(t, site, map[string]any{"on": true, "subject": "Away, Sentinel-Word", "text": "Call Sentinel-Word at home"})
	var answers strings.Builder
	for _, err := range []error{nil, hostaccounts.ErrInvalid, hostaccounts.ErrReplyDays, hostaccounts.ErrEmailStale, hostaccounts.ErrUnavailable} {
		b.err = err
		answers.WriteString(websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/reply"), body, cookie, csrf).Body.String())
	}
	answers.WriteString(websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/reply"), strings.Replace(body, `"on":true`, `"on":1`, 1), cookie, csrf).Body.String())
	store.Sync()
	entries := ""
	if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, err := os.ReadFile(path)
			entries += string(data)
			return err
		}
		return err
	}); err != nil || !strings.Contains(entries, "set-website-mailbox-reply") {
		t.Fatalf("the activity record was not written: %v %q", err, entries)
	}
	for where, text := range map[string]string{"an answer": answers.String(), "the log": logged.String(), "the activity record": entries} {
		if strings.Contains(text, "Sentinel") {
			t.Errorf("the reply is in %s: %s", where, text)
		}
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/reply"), body, cookie, csrf); w.Code != http.StatusServiceUnavailable {
		t.Fatal(w.Code)
	}
}

// The page shows 300 characters of an error's technical part
// (website-email-api.ts), and what to run is at its end.
func TestWebsiteMailboxSettingsStepsAreShownWhole(t *testing.T) {
	for err, step := range map[error]string{hostaccounts.ErrMailSettingsOff: emailSettingsStep, hostaccounts.ErrExchangeOn: emailExchangeStep} {
		if said := err.Error() + "; " + step; len(said) > 300 {
			t.Errorf("%d characters: %s", len(said), said)
		}
	}
}
