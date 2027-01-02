//go:build linux

package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeQueue is Stalwart's queue behind fakeStalwart's hook: the objects as
// its /get answers them, each with every property it has.
type fakeQueue struct {
	messages []map[string]any
	// asked are the calls' arguments, by method.
	asked map[string][]map[string]any
	// old refuses every call, as for a role without the queue; locked
	// refuses a change of that message; stop ends the answers after so many
	// changes.
	old    bool
	locked string
	stop   int
	total  int // more than there are here, when not 0
}

const queueDay = "2026-12-30T0%d:00:00Z"

func queued(id, sender string, hour int, flags []string, to map[string]any) map[string]any {
	set := map[string]any{}
	for _, flag := range flags {
		set[flag] = true
	}
	at := fmt.Sprintf(queueDay, hour)
	return map[string]any{"id": id, "createdAt": at, "nextRetry": at, "blobId": "secret-blob", "returnPath": sender, "recipients": to, "flags": set, "size": 1000, "receivedFromIp": "192.0.2.9", "priority": 0}
}

func queuedTo(status map[string]any, tries int, orcpt any) map[string]any {
	return map[string]any{"retryCount": tries, "retryDue": "2026-12-31T05:00:00Z", "notifyCount": 0, "notifyDue": "2026-12-31T05:00:00Z", "queueName": "remote", "flags": map[string]any{}, "orcpt": orcpt, "status": status,
		"expires": map[string]any{"@type": "Ttl", "expiresAt": "2027-01-02T00:00:00Z"}}
}

var waitsForConnection = map[string]any{"@type": "TemporaryFailure", "errorType": "connectionError", "errorMessage": "Connection timed out", "responseHostname": "mx.gone.example", "errorCommand": nil, "responseCode": nil, "responseEnhanced": nil, "responseMessage": nil}

func (q *fakeQueue) answer(method string, args map[string]any) (string, any, bool) {
	object, verb, _ := strings.Cut(method, "/")
	if object != queuedObject {
		return "", nil, false
	}
	if q.asked == nil {
		q.asked = map[string][]map[string]any{}
	}
	q.asked[verb] = append(q.asked[verb], args)
	if q.old {
		return "error", map[string]any{"type": "forbidden", "description": "a text of Stalwart's own"}, true
	}
	at := func(id any) int {
		return slices.IndexFunc(q.messages, func(m map[string]any) bool { return m["id"] == id })
	}
	switch verb {
	case "query":
		filter, _ := args["filter"].(map[string]any)
		part, _ := filter["returnPath"].(string)
		ids := []any{}
		for _, m := range q.messages {
			if strings.Contains(m["returnPath"].(string), part) {
				ids = append(ids, m["id"])
			}
		}
		total := max(len(ids), q.total)
		return method, map[string]any{"ids": ids[:min(len(ids), int(args["limit"].(float64)))], "total": total}, true
	case "get":
		list := []map[string]any{}
		for _, id := range args["ids"].([]any) {
			if i := at(id); i >= 0 {
				m := map[string]any{"id": id}
				for _, name := range args["properties"].([]any) {
					m[name.(string)] = q.messages[i][name.(string)]
				}
				list = append(list, m)
			}
		}
		return method, map[string]any{"list": list}, true
	}
	if q.stop > 0 && len(q.asked["set"]) > q.stop {
		return "error", map[string]any{"type": "serverFail"}, true
	}
	updated, notUpdated, destroyed, notDestroyed := map[string]any{}, map[string]any{}, []any{}, map[string]any{}
	why := func(id any) map[string]any {
		switch {
		case at(id) < 0:
			return map[string]any{"type": "notFound"}
		case id == q.locked:
			return map[string]any{"type": "forbidden", "description": "a text of Stalwart's own"}
		}
		return nil
	}
	changes, _ := args["update"].(map[string]any)
	for id, patch := range changes {
		if refused := why(id); refused != nil {
			notUpdated[id] = refused
			continue
		}
		q.messages[at(id)]["nextRetry"] = patch.(map[string]any)["nextRetry"]
		updated[id] = nil
	}
	gone, _ := args["destroy"].([]any)
	for _, id := range gone {
		if refused := why(id); refused != nil {
			notDestroyed[id.(string)] = refused
			continue
		}
		q.messages = slices.Delete(q.messages, at(id), at(id)+1)
		destroyed = append(destroyed, id)
	}
	return method, map[string]any{"updated": updated, "notUpdated": notUpdated, "destroyed": destroyed, "notDestroyed": notDestroyed}, true
}

func mailQueueFixture(t *testing.T) (*store, *fakeStalwart, *fakeQueue, *client, Account) {
	t.Helper()
	s, f, a := emailTestStore(t)
	q := &fakeQueue{}
	f.hook = q.answer
	h := handler(s)
	c := &client{configured: true, slow: &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})}}
	return s, f, q, c, a
}

func TestMailQueueListsWhoWaits(t *testing.T) {
	s, f, q, c, a := mailQueueFixture(t)
	refusal := map[string]any{"@type": "TemporaryFailure", "errorType": "unexpectedResponse", "errorCommand": "RCPT TO", "responseHostname": "mx.other.example", "responseCode": 452, "responseEnhanced": "4.2.2", "responseMessage": "Mailbox\r\nfull\x07"}
	q.messages = []map[string]any{
		queued("c3", "info@"+a.Domain, 3, []string{"authenticated"}, map[string]any{"b@gone.example": queuedTo(waitsForConnection, 2, nil), "a@gone.example": queuedTo(map[string]any{"@type": "Scheduled"}, 0, nil), "done@gone.example": queuedTo(map[string]any{"@type": "Completed", "responseCode": 250}, 1, nil)}),
		queued("b2", "info+news@"+a.Domain, 2, []string{"authenticated"}, map[string]any{"c@other.example": queuedTo(refusal, 4, nil)}),
		// It carries the website's address, and came from outside.
		queued("d4", "stranger@far.example", 4, []string{"unauthenticated"}, map[string]any{"d@gone.example": queuedTo(waitsForConnection, 1, "sales@"+a.Domain)}),
		queued("e5", "info@"+a.Domain, 5, []string{"unauthenticated"}, map[string]any{"e@gone.example": queuedTo(map[string]any{"@type": "PermanentFailure", "errorType": "somethingNew"}, 9, nil)}),
		queued("a1", "<>", 1, []string{"dsn"}, map[string]any{"f@gone.example": queuedTo(map[string]any{"@type": "TemporaryFailure", "errorType": "rateLimited"}, 0, nil)}),
	}
	got, err := c.MailQueue(context.Background(), MailQueueInput{Limit: 50})
	if err != nil || !got.Available || got.Total != 5 || got.Read != 5 || got.Matching != 5 || len(got.Messages) != 5 {
		t.Fatalf("%+v %v", got, err)
	}
	// The longest waiting first.
	if strings.Join(got.IDs, " ") != "a1 b2 c3 d4 e5" || got.Messages[0].ID != "a1" {
		t.Fatalf("%v", got.IDs)
	}
	website := func(kind, name string) MailQueueOwner { return MailQueueOwner{kind, a.ID, a.Domain, name} }
	for i, want := range []MailQueueOwner{{Kind: "notice"}, website("mailbox", "info"), website("mailbox", "info"), website("forwarder", "sales"), {Kind: "other"}} {
		if got.Messages[i].Owner != want {
			t.Errorf("%s: %+v, want %+v", got.Messages[i].ID, got.Messages[i].Owner, want)
		}
	}
	m := got.Messages[2]
	if m.Delivered != 1 || m.Attempts != 2 || len(m.To) != 2 || m.To[0].Address != "a@gone.example" || m.To[0].Why != "" || m.To[1].Why != "connection" || m.To[1].Answer != "Connection timed out" || m.To[1].Server != "mx.gone.example" || m.NextTry.IsZero() {
		t.Errorf("%+v", m)
	}
	if r := got.Messages[1].To[0]; r.Why != "answer" || r.Code != 452 || r.Enhanced != "4.2.2" || r.Answer != "Mailbox full" {
		t.Errorf("%+v", r)
	}
	if r := got.Messages[4].To[0]; r.Why != "other" || !r.GaveUp || !r.NextTry.IsZero() || !got.Messages[4].NextTry.IsZero() {
		t.Errorf("%+v", r)
	}
	if got.Messages[0].To[0].Why != "limit" {
		t.Errorf("%+v", got.Messages[0])
	}
	// The mailbox that signed in owns the sender, whoever else writes it.
	if top := got.Senders[0]; top.Sender != "info@"+a.Domain || top.Messages != 2 || top.Recipients != 3 || top.Bytes != 2000 || top.Owner != website("mailbox", "info") || top.Oldest.Hour() != 3 {
		t.Errorf("%+v", got.Senders)
	}
	// Neither the text's id nor the address it came from is asked for.
	for _, args := range q.asked["get"] {
		if text, _ := json.Marshal(args["properties"]); strings.Contains(string(text), "blobId") || strings.Contains(string(text), "Ip") || args["properties"] == nil {
			t.Errorf("asked for %s", text)
		}
	}
	// One sender's only, page by page.
	got, err = c.MailQueue(context.Background(), MailQueueInput{Sender: "info@" + a.Domain, Offset: 1, Limit: 1})
	if err != nil || got.Total != 5 || got.Matching != 2 || len(got.Messages) != 1 || got.Messages[0].ID != "e5" || strings.Join(got.IDs, " ") != "c3 e5" || len(got.Senders) != 4 {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err = c.MailQueue(context.Background(), MailQueueInput{Offset: 2000, Limit: 50}); err != nil || len(got.Messages) != 0 || got.Matching != 5 {
		t.Fatalf("%+v %v", got, err)
	}
	// No change was journaled, and a server without a key has no queue.
	if events, err := s.mailQueueEvents(); err != nil || len(events) != 0 {
		t.Fatalf("%v %v", events, err)
	}
	f.down = true
	if _, err = c.MailQueue(context.Background(), MailQueueInput{Limit: 50}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	s.mail = &stalwartJMAP{stalwartAddress, t.TempDir(), 0}
	if got, err = c.MailQueue(context.Background(), MailQueueInput{Limit: 50}); err != nil || got.Available || got.Messages == nil || got.Senders == nil {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestMailQueueReadsALongQueueInPart(t *testing.T) {
	_, _, q, c, a := mailQueueFixture(t)
	to := map[string]any{}
	for i := range 25 {
		to[fmt.Sprintf("r%02d@gone.example", i)] = queuedTo(waitsForConnection, 1, nil)
	}
	for i := range maxQueueRead + 30 {
		sender := "shop@far.example"
		if i >= maxQueueRead {
			sender = "late@" + a.Domain
		}
		q.messages = append(q.messages, queued(fmt.Sprintf("m%d", i), sender, 1, []string{"authenticated"}, to))
	}
	q.messages = append(q.messages, queued("x1", "translate@"+a.Domain, 1, nil, to))
	got, err := c.MailQueue(context.Background(), MailQueueInput{Limit: maxQueuePage})
	if err != nil || got.Total != maxQueueRead+31 || got.Read != maxQueueRead || got.Matching != maxQueueRead || len(got.IDs) != maxQueueChange || len(got.Messages) != maxQueuePage {
		t.Fatalf("%d of %d, %d ids, %d messages, %v", got.Read, got.Total, len(got.IDs), len(got.Messages), err)
	}
	if m := got.Messages[0]; len(m.To) != maxQueueTo || m.ToMore != 15 || got.Senders[0].Recipients != 25*maxQueueRead {
		t.Errorf("%+v", m)
	}
	for _, args := range q.asked["get"] {
		if len(args["ids"].([]any)) > stalwartQueueGet {
			t.Fatal("one request asked for too much")
		}
	}
	// A sender past what was read is asked for by name, and compared whole.
	got, err = c.MailQueue(context.Background(), MailQueueInput{Sender: "late@" + a.Domain, Limit: 10})
	if err != nil || got.Matching != 30 || len(got.Messages) != 10 || got.Total != maxQueueRead+31 {
		t.Fatalf("%+v %v", got.Matching, err)
	}
}

// However many admins read the queue, which can take long, one of the slots
// for reads of email stays free for the websites' Email pages.
func TestMailQueueLeavesASlotForEmail(t *testing.T) {
	s, _, q, c, a := mailQueueFixture(t)
	q.messages = []map[string]any{queued("a1", "info@"+a.Domain, 1, nil, map[string]any{"b@gone.example": queuedTo(waitsForConnection, 1, nil)})}
	begun, hold := make(chan struct{}, 4), make(chan struct{})
	s.mail = &slowQueue{mailSystem: s.mail, begun: begun, hold: hold}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var lists sync.WaitGroup
	for range 3 {
		lists.Go(func() { _, _ = c.MailQueue(ctx, MailQueueInput{Limit: 10}) })
	}
	<-begun
	select {
	case <-begun:
		t.Error("two lists of the queue were read at once")
	case <-time.After(200 * time.Millisecond):
	}
	if n := len(s.emailReads); n != 1 {
		t.Errorf("the lists hold %d of the %d slots for email", n, maxEmailReads)
	}
	// One that gives up while it waits holds nothing.
	gone, leave := context.WithCancel(ctx)
	leave()
	if _, err := s.mailQueue(gone, MailQueueInput{Limit: 10}); err != ErrUnavailable {
		t.Error(err)
	}
	close(hold)
	lists.Wait()
	if len(s.emailReads) != 0 {
		t.Error("a slot was not given back")
	}
}

// slowQueue answers a list of the queue only once hold is closed.
type slowQueue struct {
	mailSystem
	begun chan<- struct{}
	hold  <-chan struct{}
}

func (q *slowQueue) Queued(ctx context.Context, sender string, limit int) ([]stalwartQueued, int, error) {
	q.begun <- struct{}{}
	<-q.hold
	return q.mailSystem.Queued(ctx, sender, limit)
}

func TestMailQueueRetryAndRemove(t *testing.T) {
	s, _, q, c, _ := mailQueueFixture(t)
	to := map[string]any{"b@gone.example": queuedTo(waitsForConnection, 2, nil)}
	for i := range 250 {
		q.messages = append(q.messages, queued(fmt.Sprintf("m%d", i), "info@far.example", 1, nil, to))
	}
	q.locked = "m7"
	before := time.Now().UTC().Truncate(time.Second)
	out, err := c.RetryQueued(context.Background(), MailQueueChangeInput{IDs: []string{"m1", "m7", "nothere"}}, "test operator")
	if err != nil || out != (MailQueueChange{Done: 1, Gone: 1, Failed: 1}) {
		t.Fatalf("%+v %v", out, err)
	}
	if at, err := time.Parse(time.RFC3339, q.messages[1]["nextRetry"].(string)); err != nil || at.Before(before) || at.After(time.Now()) {
		t.Fatalf("%v %v", q.messages[1]["nextRetry"], err)
	}
	// Only the time of the next try is changed.
	if text, _ := json.Marshal(q.asked["set"][0]); strings.Count(string(text), `"nextRetry"`) != 3 || strings.Contains(string(text), "recipients") {
		t.Fatalf("%s", text)
	}
	ids := make([]string, 250)
	for i := range ids {
		ids[i] = fmt.Sprintf("m%d", i)
	}
	if out, err = c.RemoveQueued(context.Background(), MailQueueChangeInput{IDs: ids}, "test operator"); err != nil || out != (MailQueueChange{Done: 249, Failed: 1}) || len(q.messages) != 1 {
		t.Fatalf("%+v %v, %d left", out, err, len(q.messages))
	}
	// Stalwart stops answering in the middle: the journal has what it said.
	for _, id := range ids {
		if id != "m7" {
			q.messages = append(q.messages, queued(id, "info@far.example", 1, nil, to))
		}
	}
	q.locked, q.stop = "", len(q.asked["set"])+1
	if _, err = c.RemoveQueued(context.Background(), MailQueueChangeInput{IDs: ids}, "test operator"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	events, err := s.mailQueueEvents()
	if err != nil || len(events) != 6 {
		t.Fatalf("%+v %v", events, err)
	}
	if e := events[1]; e.Action != "retry" || e.Status != "done" || e.Messages != 3 || e.Done != 1 || e.Gone != 1 || e.Failed != 1 || e.Actor != "test operator" || e.OperationID != events[0].OperationID || events[0].Status != "requested" {
		t.Errorf("%+v", e)
	}
	if e := events[5]; e.Action != "remove" || e.Status != "failed" || e.Done != 100 || e.Failed != 150 {
		t.Errorf("%+v", e)
	}
}

func TestMailQueueOfAnOlderSetup(t *testing.T) {
	_, _, q, c, _ := mailQueueFixture(t)
	q.old = true
	if _, err := c.MailQueue(context.Background(), MailQueueInput{Limit: 50}); !errors.Is(err, ErrMailQueueOld) {
		t.Error(err)
	}
	if _, err := c.RetryQueued(context.Background(), MailQueueChangeInput{IDs: []string{"a"}}, "test operator"); !errors.Is(err, ErrMailQueueOld) {
		t.Error(err)
	}
	if _, err := c.RemoveQueued(context.Background(), MailQueueChangeInput{IDs: []string{"a"}}, "test operator"); !errors.Is(err, ErrMailQueueOld) {
		t.Error(err)
	}
}

// What the client refuses, the broker refuses too, before it asks Stalwart or
// writes a row.
func TestMailQueueRefusesOtherInput(t *testing.T) {
	s, f, q, c, _ := mailQueueFixture(t)
	ctx := context.Background()
	many := make([]string, maxQueueChange+1)
	for i := range many {
		many[i] = fmt.Sprintf("m%d", i)
	}
	for name, ids := range map[string][]string{"none": {}, "nil": nil, "too many": many, "twice": {"a", "a"}, "upper case": {"A"}, "empty": {""}, "long": {strings.Repeat("a", 14)}, "a reference": {"#a"}, "a pointer": {"a/recipients"}, "a line": {"a\n"}} {
		if _, err := c.RemoveQueued(ctx, MailQueueChangeInput{ids}, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("client, %s: %v", name, err)
		}
		if _, err := s.removeQueued(ctx, MailQueueChangeInput{ids}, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("remove, %s: %v", name, err)
		}
		if _, err := s.retryQueued(ctx, MailQueueChangeInput{ids}, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("retry, %s: %v", name, err)
		}
	}
	if _, err := s.removeQueued(ctx, MailQueueChangeInput{[]string{"a"}}, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("no actor: %v", err)
	}
	for _, in := range []MailQueueInput{{}, {Limit: maxQueuePage + 1}, {Limit: 1, Offset: -1}, {Limit: 1, Offset: maxQueueRead + 1}, {Limit: 1, Sender: "a\nb"}, {Limit: 1, Sender: strings.Repeat("a", maxQueueAddress+1)}} {
		if _, err := s.mailQueue(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	h := handler(s)
	for _, r := range []struct {
		method, path, body string
		code               int
	}{
		{"GET", "/v1/mail-queue/list", "", 404},
		{"POST", "/v1/mail-queue/pause", `{"input":{},"actor":"a"}`, 404},
		{"POST", "/v1/mail-queue/remove", `{"input":{"ids":["a"],"filter":{}},"actor":"a"}`, 422},
		{"POST", "/v1/mail-queue/remove", `{"input":{"ids":["a"]}}`, 422},
		{"POST", "/v1/mail-queue/retry", `{"input":{"ids":"a"},"actor":"a"}`, 422},
		{"POST", "/v1/mail-queue/list", `{"input":{"sender":"","offset":0,"limit":1,"properties":["blobId"]},"actor":"a"}`, 422},
	} {
		req := httptest.NewRequest(r.method, "http://unix"+r.path, strings.NewReader(r.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		if h.ServeHTTP(w, req); w.Code != r.code && !(r.code == 422 && w.Code == 400) {
			t.Errorf("%s %s %s: %d %s", r.method, r.path, r.body, w.Code, w.Body)
		}
	}
	if len(q.asked) != 0 || len(f.calls) != 0 {
		t.Errorf("Stalwart was asked: %v", f.calls)
	}
	if events, err := s.mailQueueEvents(); err != nil || len(events) != 0 {
		t.Errorf("%v %v", events, err)
	}
}

// An address someone outside chose never keeps the list from being read, and
// answers of Stalwart's that make no sense are refused.
func TestMailQueueOddAnswers(t *testing.T) {
	_, f, q, c, _ := mailQueueFixture(t)
	odd := strings.Repeat("é", 400)
	q.messages = []map[string]any{queued("a1", "\x01", 1, nil, map[string]any{odd: queuedTo(map[string]any{"@type": "TemporaryFailure", "errorType": "unexpectedResponse", "responseCode": 99, "responseEnhanced": "0.0.0", "responseMessage": strings.Repeat("<", 5000)}, 1, nil)})}
	got, err := c.MailQueue(context.Background(), MailQueueInput{Limit: 1})
	if err != nil || got.Messages[0].Sender != "?" || len(got.Messages[0].To[0].Address) > maxQueueAddress {
		t.Fatalf("%+v %v", got, err)
	}
	if r := got.Messages[0].To[0]; r.Code != 0 || r.Enhanced != "" || len(r.Answer) > maxQueueText {
		t.Errorf("%+v", r)
	}
	for name, result := range map[string]any{
		"no total":     map[string]any{"ids": []string{}},
		"another id":   map[string]any{"ids": []string{"A b"}, "total": 1},
		"a small sum":  map[string]any{"ids": []string{"a1"}, "total": 0},
		"no list":      map[string]any{},
		"too many ids": map[string]any{"ids": make([]string, maxQueueRead+1), "total": maxQueueRead + 1},
	} {
		f.hook = func(method string, args map[string]any) (string, any, bool) {
			return method, result, method == queuedObject+"/query"
		}
		if _, err := c.MailQueue(context.Background(), MailQueueInput{Limit: 1}); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	f.hook = func(method string, args map[string]any) (string, any, bool) {
		if method == queuedObject+"/get" {
			return method, map[string]any{"list": []any{queued("zz", "a@b.example", 1, nil, map[string]any{})}}, true
		}
		return q.answer(method, args)
	}
	if _, err := c.MailQueue(context.Background(), MailQueueInput{Limit: 1}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a message not asked for: %v", err)
	}
}

func TestMailQueueJournalIsBounded(t *testing.T) {
	s, _, _, _, _ := mailQueueFixture(t)
	for range maxQueueEvents + 20 {
		if err := s.appendMailQueueEvent(MailQueueEvent{OperationID: strings.Repeat("a", 32), Action: "retry", Status: "requested", Actor: "one", Messages: 1}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := s.mailQueueEvents()
	if err != nil || len(events) != maxQueueEvents || events[0].Sequence != 21 {
		t.Fatalf("%d %v", len(events), err)
	}
}
