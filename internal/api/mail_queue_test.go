package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

// The broker fake's mail queue: what a list and a change answer, and each
// one asked for.
var (
	mailQueueNow     hostaccounts.MailQueue
	mailQueueChanged hostaccounts.MailQueueChange
	mailQueueErr     error
	mailQueueRuns    []string
)

func (b *sitesBroker) MailQueue(_ context.Context, in hostaccounts.MailQueueInput) (hostaccounts.MailQueue, error) {
	mailQueueRuns = append(mailQueueRuns, fmt.Sprintf("list %q %d %d", in.Sender, in.Offset, in.Limit))
	return mailQueueNow, mailQueueErr
}

func (b *sitesBroker) RetryQueued(_ context.Context, in hostaccounts.MailQueueChangeInput, actor string) (hostaccounts.MailQueueChange, error) {
	mailQueueRuns = append(mailQueueRuns, "retry "+strings.Join(in.IDs, ",")+" "+actor)
	return mailQueueChanged, mailQueueErr
}

func (b *sitesBroker) RemoveQueued(_ context.Context, in hostaccounts.MailQueueChangeInput, actor string) (hostaccounts.MailQueueChange, error) {
	mailQueueRuns = append(mailQueueRuns, "remove "+strings.Join(in.IDs, ",")+" "+actor)
	return mailQueueChanged, mailQueueErr
}

func resetMailQueue(account string) {
	at := time.Date(2027, 1, 1, 6, 0, 0, 0, time.UTC)
	owner := hostaccounts.MailQueueOwner{Kind: "mailbox", AccountID: account, Website: "shop.example", Name: "info"}
	mailQueueNow = hostaccounts.MailQueue{Available: true, Total: 1, Read: 1, Matching: 1, IDs: []string{"abc"},
		Senders: []hostaccounts.MailQueueSender{{Sender: "info@shop.example", Owner: owner, Messages: 1, Recipients: 1, Bytes: 900, Oldest: at}},
		Messages: []hostaccounts.MailQueueMessage{{ID: "abc", Sender: "info@shop.example", Owner: owner, Bytes: 900, Since: at, NextTry: at.Add(time.Hour), Attempts: 2,
			To: []hostaccounts.MailQueueRecipient{{Address: "a@gone.example", Attempts: 2, NextTry: at.Add(time.Hour), Why: "connection", Server: "mx.gone.example", Answer: "Connection timed out"}}}}}
	mailQueueChanged, mailQueueErr, mailQueueRuns = hostaccounts.MailQueueChange{Done: 2, Gone: 1}, nil, nil
}

func TestMailQueueListRetryRemove(t *testing.T) {
	f, _, _, _, site := actionsFixture(t)
	resetMailQueue(site.AccountID)
	cookie, csrf := websiteSignIn(t, f)
	w := websiteRequest(f.handler, "GET", mailQueuePath, nil, cookie, "")
	var got MailQueueReport
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Available || got.PageSize != 50 || len(got.Messages) != 1 || got.Messages[0].To[0].Answer != "Connection timed out" || got.Senders[0].Owner.AccountID != site.AccountID {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w = websiteRequest(f.handler, "GET", mailQueuePath+"?sender=%3C%3E&offset=50", nil, cookie, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"offset":50`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, op := range []string{"retry", "remove"} {
		if w = websiteRequest(f.handler, "POST", mailQueuePath+"/"+op, map[string]any{"ids": []string{"abc", "d2", "e3"}}, cookie, csrf); w.Code != 200 || !strings.Contains(w.Body.String(), `"done":2,"gone":1,"failed":0`) {
			t.Fatalf("%s: %d %s", op, w.Code, w.Body)
		}
	}
	if len(mailQueueRuns) != 4 || mailQueueRuns[0] != `list "" 0 50` || mailQueueRuns[1] != `list "<>" 50 50` || !strings.HasPrefix(mailQueueRuns[2], "retry abc,d2,e3 local-operator") || !strings.HasPrefix(mailQueueRuns[3], "remove abc,d2,e3 local-operator") {
		t.Fatalf("%q", mailQueueRuns)
	}
}

// Nobody, a customer, a reseller, and every kind of API token: none sees or
// changes the queue.
func TestMailQueueIsForAdminsOnly(t *testing.T) {
	rig := newResellerRig(t, 2)
	resetMailQueue(rig.first)
	calls := []struct{ method, path string }{{"GET", ""}, {"GET", "?sender=info%40shop.example"}, {"POST", "/retry"}, {"POST", "/remove"}}
	tokens := map[string]string{"default": createToken(t, rig.handler, rig.admin.cookie, rig.admin.csrf, "billing").Token}
	for _, scope := range []string{"look", "websites", "websites_sign_in", "admin"} {
		tokens[scope] = createScopedToken(t, rig.siteFixture, rig.admin.cookie, rig.admin.csrf, scope)
	}
	for _, c := range calls {
		var body any
		if c.method == "POST" {
			body = map[string]any{"ids": []string{"abc"}}
		}
		if w := websiteRequest(rig.handler, c.method, mailQueuePath+c.path, body, nil, ""); w.Code != 401 {
			t.Errorf("nobody %v: %d %s", c, w.Code, w.Body)
		}
		for name, who := range map[string]login{"customer": rig.bakery, "another customer": rig.rival, "reseller": rig.agency} {
			if w := websiteRequest(rig.handler, c.method, mailQueuePath+c.path, body, who.cookie, who.csrf); w.Code != 403 || problem(w) != "customer_not_allowed" {
				t.Errorf("%s %v: %d %s", name, c, w.Code, w.Body)
			}
		}
		for name, token := range tokens {
			if w := tokenRequest(rig.handler, c.method, mailQueuePath+c.path, token); w.Code != 403 && w.Code != 401 {
				t.Errorf("token %s %v: %d %s", name, c, w.Code, w.Body)
			}
		}
	}
	if slices.ContainsFunc(tokenAreas, func(area string) bool { return strings.HasPrefix(mailQueuePath+"/", area+"/") }) {
		t.Error("an API token reaches the mail queue")
	}
	// A change needs the page's own origin, CSRF and its one field.
	if w := websiteRequest(rig.handler, "POST", mailQueuePath+"/remove", map[string]any{"ids": []string{"abc"}}, rig.admin.cookie, ""); w.Code != 403 {
		t.Errorf("no CSRF: %d %s", w.Code, w.Body)
	}
	for _, body := range []any{map[string]any{"ids": "abc"}, map[string]any{"ids": []int{1}}, map[string]any{"ids": []string{"abc"}, "sender": "x"}, map[string]any{"IDs": []string{"abc"}}, []any{}, map[string]any{"ids": []string{strings.Repeat("a", maxMailQueueBody)}}} {
		if w := websiteRequest(rig.handler, "POST", mailQueuePath+"/remove", body, rig.admin.cookie, rig.admin.csrf); w.Code != 422 && w.Code != 400 && w.Code != 413 {
			t.Errorf("%.80v: %d %s", body, w.Code, w.Body)
		}
	}
	for _, c := range []struct{ method, path string }{{"POST", ""}, {"POST", "/abc"}, {"POST", "/remove/abc"}, {"DELETE", ""}, {"DELETE", "/remove"}, {"GET", "/abc"}, {"GET", "/remove"}} {
		if w := websiteRequest(rig.handler, c.method, mailQueuePath+c.path, map[string]any{"ids": []string{"abc"}}, rig.admin.cookie, rig.admin.csrf); w.Code < 400 {
			t.Errorf("%v: %d %s", c, w.Code, w.Body)
		}
	}
	if len(mailQueueRuns) != 0 {
		t.Fatalf("ran %q", mailQueueRuns)
	}
}

func TestMailQueueProblemsInWords(t *testing.T) {
	f, _, _, _, site := actionsFixture(t)
	resetMailQueue(site.AccountID)
	cookie, csrf := websiteSignIn(t, f)
	for _, c := range []struct {
		err                                       error
		list, change                              int
		listDetail, changeDetail, technical, word string
	}{
		{hostaccounts.ErrInvalid, 422, 422, "Open the mail queue again", "Choose 1 to 500 messages", "", ""},
		{hostaccounts.ErrMailQueueOld, 409, 409, "Run the installer again", "Run the installer again", "--mail-host NAME", "mail_queue_old"},
		{hostaccounts.ErrUnavailable, 503, 503, "Email itself may still work", "cannot tell whether every message was changed", "account service:", ""},
	} {
		mailQueueErr = c.err
		w := websiteRequest(f.handler, "GET", mailQueuePath, nil, cookie, "")
		if w.Code != c.list || !strings.Contains(problemDetail(t, w), c.listDetail) || !strings.Contains(w.Body.String(), c.technical) || problem(w) != c.word {
			t.Errorf("list %v: %d %s", c.err, w.Code, w.Body)
		}
		w = websiteRequest(f.handler, "POST", mailQueuePath+"/retry", map[string]any{"ids": []string{"abc"}}, cookie, csrf)
		if w.Code != c.change || !strings.Contains(problemDetail(t, w), c.changeDetail) || !strings.Contains(w.Body.String(), c.technical) || problem(w) != c.word {
			t.Errorf("retry %v: %d %s", c.err, w.Code, w.Body)
		}
	}
	mailQueueErr = hostaccounts.ErrEmailOff
	if w := websiteRequest(f.handler, "POST", mailQueuePath+"/remove", map[string]any{"ids": []string{"abc"}}, cookie, csrf); w.Code != 409 || problemDetail(t, w) != mailQueueNoEmail {
		t.Errorf("no email: %d %s", w.Code, w.Body)
	}
	f.handler = New(Options{Operator: f.manager, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	if w := websiteRequest(f.handler, "GET", mailQueuePath, nil, cookie, ""); w.Code != 503 || !strings.Contains(problemDetail(t, w), "Update Sifruno") {
		t.Errorf("no Panel helper: %d %s", w.Code, w.Body)
	}
}

// The activity record says who did it and to how many, with no address.
func TestMailQueueChangesAreInTheActivityRecord(t *testing.T) {
	a := newActivityFixture(t)
	resetMailQueue(a.site.AccountID)
	cookie, csrf := websiteSignIn(t, a.siteFixture)
	for _, op := range []string{"retry", "remove"} {
		if w := websiteRequest(a.handler, "POST", mailQueuePath+"/"+op, map[string]any{"ids": []string{"abc", "d2", "e3"}}, cookie, csrf); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		wantEntry(t, a.newest(t), "local-operator", false, op+"-mail-queue", map[string]string{"messages": "3"}, 200)
	}
	mailQueueErr = hostaccounts.ErrUnavailable
	websiteRequest(a.handler, "POST", mailQueuePath+"/remove", map[string]any{"ids": []string{"abc"}}, cookie, csrf)
	wantEntry(t, a.newest(t), "local-operator", false, "remove-mail-queue", map[string]string{"messages": "1"}, 503)
}
