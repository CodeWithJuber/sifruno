package api

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"sifruno/internal/webhooks"
)

var updateWebhookAnswers = flag.Bool("update-webhook-answers", false, "rewrite "+webhookAnswersFile+" from the real handler's answers")

// webhookAnswersFile is what the real handler answers, which the panel's own
// reader is tested with (web/src/lib/webhooks-api.test.mjs).
const webhookAnswersFile = "testdata/webhooks-answers.json"

func TestWebhookAnswersFile(t *testing.T) {
	r := newWebhooksRig(t)
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	p := &toldProgram{}
	hooks, _, err := webhooks.Open(filepath.Join(realTempDir(t), "webhooks"), webhooks.Options{Client: &http.Client{Transport: p}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	r.options.Webhooks = hooks
	r.handler = New(r.options)
	type answer struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	answers := map[string]answer{}
	ask := func(name, method, path string, body any) *httptest.ResponseRecorder {
		w := r.ask(r.admin, method, path, body)
		if name != "" {
			answers[name] = answer{w.Code, json.RawMessage(w.Body.Bytes())}
		}
		return w
	}
	ask("empty", "GET", webhooksPath, nil)
	first := readWebhooks(t, ask("added", "POST", webhooksPath, webhookSave("Billing", hookPtr(hookAddress), []string{"website.created", "customer.created"}, true, 0))).Webhooks[0].ID
	one := webhooksPath + "/" + first
	second := readWebhooks(t, ask("", "POST", webhooksPath, webhookSave("Chat", hookPtr("https://chat.example.net/hook"), []string{"backup.failed"}, false, 1))).Webhooks[1].ID

	now = now.Add(time.Minute)
	ask("tested", "POST", one+"/test", map[string]any{})
	p.fail = true
	ask("test that failed", "POST", one+"/test", map[string]any{})
	now = now.Add(time.Minute)
	hooks.Record(webhooks.Event{Type: webhooks.WebsiteCreated, Data: webhooks.Data{Website: &webhooks.Website{ID: "a", Domain: "shop.example.com"}}})
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); hooks.Run(ctx) }()
	for {
		if v, err := hooks.View(); err != nil || v.Deliveries[0].Tries == 1 {
			break
		}
	}
	stop()
	<-done
	now = now.Add(time.Second)
	hooks.Record(webhooks.Event{Type: webhooks.CustomerCreated, Data: webhooks.Data{Customer: "bakery"}})
	ask("replaced", "POST", one+"/secret", map[string]any{"expected_revision": 2})
	ask("failing", "GET", webhooksPath, nil)
	ask("refused, stale", "POST", one+"/remove", map[string]any{"expected_revision": 1})
	ask("refused, gone", "POST", webhooksPath+"/wh_0000000000000000/remove", map[string]any{"expected_revision": 3})
	ask("refused, the address", "POST", one, webhookSave("Billing", hookPtr("http://crm.example.com/x"), []string{"website.created"}, true, 3))

	raw, err := json.MarshalIndent(answers, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.NewReplacer(first, "wh_1111111111111111", second, "wh_2222222222222222").Replace(string(raw)) + "\n"
	messages := 0
	named := map[string]string{}
	got = regexp.MustCompile(`msg_[0-9a-f]{32}`).ReplaceAllStringFunc(got, func(id string) string {
		if named[id] == "" {
			messages++
			named[id] = fmt.Sprintf("msg_%032d", messages)
		}
		return named[id]
	})
	got = regexp.MustCompile(`whsec_[A-Za-z0-9+/=]+`).ReplaceAllString(got, "whsec_EXAMPLE")
	// The next try is up to a tenth later than said, by chance.
	got = regexp.MustCompile(`("next_try": "2027-01-01T10:03):[0-9.]+Z`).ReplaceAllString(got, "$1:00Z")
	if *updateWebhookAnswers {
		if err := os.WriteFile(webhookAnswersFile, []byte(got), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if want, err := os.ReadFile(webhookAnswersFile); err != nil || string(want) != got {
		t.Fatalf("%s is not what the handler answers (%v). Run: go test ./internal/api -run TestWebhookAnswersFile -update-webhook-answers, then node --test web/src/lib/webhooks-api.test.mjs\n%s", webhookAnswersFile, err, got)
	}
}
