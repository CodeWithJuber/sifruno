package api

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"sifruno/internal/operator"
)

// The email says what the message an admin copies says: the panel's test
// (web/src/lib/outmail-api.test.mjs) reads the same file.
func TestSetupLinkText(t *testing.T) {
	want, err := os.ReadFile("testdata/setup-email.txt")
	if err != nil {
		t.Fatal(err)
	}
	link := operator.WaitingLink{Username: "alice", Name: " Alice Baker ", URL: "https://panel.example.test:2083/setup#LINK"}
	if got := setupLinkText(link); got != string(want) {
		t.Fatalf("the message is\n%s", got)
	}
	link.Name = ""
	if got := setupLinkText(link); !strings.HasPrefix(got, "Hello alice,\n") {
		t.Fatalf("without a name it starts %q", got[:30])
	}
}

func TestEmailSetupLink(t *testing.T) {
	f, ms := outmailFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	post := func(path string, body any, want int) string {
		t.Helper()
		w := websiteRequest(f.handler, "POST", path, body, cookie, csrf)
		noMailSecret(t, w)
		if w.Code != want {
			t.Fatalf("POST %s: %d, want %d: %s", path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	link := func(answer string) string {
		t.Helper()
		var v struct {
			SetupLink string `json:"setup_link"`
		}
		if err := json.Unmarshal([]byte(answer), &v); err != nil {
			t.Fatal(err)
		}
		_, token, ok := strings.Cut(v.SetupLink, "#")
		if !ok {
			t.Fatalf("no link in %s", answer)
		}
		return token
	}
	var sites struct {
		Items []struct {
			AccountID string `json:"account_id"`
		} `json:"sites"`
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites", nil, cookie, ""); json.Unmarshal(w.Body.Bytes(), &sites) != nil || len(sites.Items) == 0 {
		t.Fatalf("websites: %d %s", w.Code, w.Body.String())
	}
	site := sites.Items[0].AccountID
	first := link(post("/api/v1/session/customers", map[string]any{"username": "alice", "websites": []string{site}, "name": "Alice Baker"}, 200))
	person := link(post("/api/v1/session/customers/alice/people", map[string]any{"username": "alice.ali", "name": ""}, 200))
	send := func(username, token, to string, want int) string {
		t.Helper()
		answer := post(setupLinkEmailPath, map[string]any{"username": username, "token": token, "to": to}, want)
		if strings.Contains(answer, token) && token != "" {
			t.Fatalf("the answer holds the link: %s", answer)
		}
		return answer
	}

	// A panel without an address of its own, then without an email account.
	if got := send("alice", first, "alice@example.test", 422); !strings.Contains(got, "no address of its own") {
		t.Fatal(got)
	}
	f.manager.SetPublicAddress("https://panel.example.test:2083")
	if got := send("alice", first, "alice@example.test", 422); !strings.Contains(got, "no email account is saved") {
		t.Fatal(got)
	}
	post(outgoingEmailPath, accountBody(0), 200)
	if s, err := ms.Read(); err != nil || !s.Set() {
		t.Fatal("no account", err)
	}

	send("alice", first, "alice@example.test\r\nRCPT TO:<b@example.test>", 422)
	send("alice", first, "", 422)
	// Not the login's own link: another's, a wrong one, none.
	send("alice", person, "alice@example.test", 404)
	send("alice.ali", first, "alice@example.test", 404)
	send("alice", strings.Repeat("A", len(first)), "alice@example.test", 404)
	send("alice", "", "alice@example.test", 404)
	post(setupLinkEmailPath, map[string]any{"username": "alice", "token": first, "to": "alice@example.test", "subject": "Hello"}, 422)

	// smtp.example.test does not exist, so the send itself fails, in words.
	for username, token := range map[string]string{"alice": first, "alice.ali": person} {
		if got := send(username, token, "alice@example.test", 200); !strings.Contains(got, `"delivered":false`) || !strings.Contains(got, "Not sent: ") {
			t.Fatal(got)
		}
	}
	// A newer link ends the one before.
	second := link(post("/api/v1/session/customers/alice/setup-link", map[string]any{}, 200))
	send("alice", first, "alice@example.test", 404)
	send("alice", second, "alice@example.test", 200)
	// A link opens nothing while sign-in is off for its login, or for the
	// customer it belongs to, and the answer says that it is.
	post("/api/v1/session/customers/alice/state", map[string]any{"disabled": true}, 200)
	for username, token := range map[string]string{"alice": second, "alice.ali": person} {
		if got := send(username, token, "alice@example.test", 422); !strings.Contains(got, "sign-in is turned off") {
			t.Fatal(got)
		}
	}
	post("/api/v1/session/customers/alice/state", map[string]any{"disabled": false}, 200)
	send("alice.ali", person, "alice@example.test", 200)
}
