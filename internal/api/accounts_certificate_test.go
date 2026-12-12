package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/acme"
	"sifruno/internal/hostaccounts"
)

// brokerAnswer answers a state change as the account broker does: its
// answer carries the site's PHP, aliases and certificate (withWeb), but
// never whether the site folder changed, which only the account list says.
type brokerAnswer struct{ *sitesBroker }

func (b brokerAnswer) SetState(ctx context.Context, id string, in hostaccounts.StateInput, actor string) (hostaccounts.Account, error) {
	a, err := b.sitesBroker.SetState(ctx, id, in, actor)
	a.SiteFolderChanged = false
	return a, err
}

// Resuming an account on the Hosting accounts screen asks for its
// certificate at once, in the background, as resuming it on the website's
// page does: the renewal check skips a suspended account and may be 12
// hours away. A suspend asks for nothing, nor does a resume of an account
// already active, nor a state change that failed, nor a resume of an
// account the web server does not serve (its PHP is off or its site folder
// changed), nor a resume when the account list could not be read first.
func TestResumingAnAccountAsksForItsCertificate(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	certs := &certificatesFake{waiting: map[string][]string{}, done: make(chan struct{}, 10)}
	f.handler = New(Options{Operator: f.manager, Accounts: brokerAnswer{broker}, Wizard: runner, Certificates: certs, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	notAfter := time.Now().Add(10 * 24 * time.Hour).Truncate(time.Second)
	broker.change(site.AccountID, func(a *hostaccounts.Account) {
		a.Certificate = hostaccounts.CertificateState{NotAfter: notAfter.Unix(), Fingerprint: strings.Repeat("ab", 32), Names: "example.com,www.example.com"}
		a.SiteDomains = &hostaccounts.SiteDomainsSummary{Aliases: []string{"www.example.com"}}
	})
	cookie, csrf := websiteSignIn(t, f)
	path := "/api/v1/accounts/" + site.AccountID + "/state"
	revision := site.Revision
	request := func(to string, expected uint64) (int, hostaccounts.Account) {
		t.Helper()
		w := websiteRequest(f.handler, "POST", path, map[string]any{"state": to, "expected_revision": expected, "reason": "billing"}, cookie, csrf)
		var got hostaccounts.Account
		if w.Code == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
		}
		return w.Code, got
	}
	state := func(to string) {
		t.Helper()
		code, got := request(to, revision)
		if code != 200 || got.State != to {
			t.Fatalf("state %d %q after asking for %q", code, got.State, to)
		}
		revision = got.Revision
	}
	refreshes := func() []acme.Site {
		certs.mu.Lock()
		defer certs.mu.Unlock()
		return slices.Clone(certs.refreshed)
	}
	none := func(what string) {
		t.Helper()
		select {
		case <-certs.done:
			t.Fatalf("%s asked for a certificate: %+v", what, refreshes())
		case <-time.After(200 * time.Millisecond):
		}
	}

	state("suspended")
	none("a suspend")
	state("active")
	s := certs.last(t)
	if s.AccountID != site.AccountID || s.Domain != "example.com" || !s.Active || !s.Live || s.Revision != revision || !s.NotAfter.Equal(notAfter) || !slices.Equal(s.Aliases, []string{"www.example.com"}) || !slices.Equal(s.Covered, []string{"example.com", "www.example.com"}) {
		t.Fatalf("refresh %+v", s)
	}
	none("the same resume a second time")
	state("active")
	none("a resume of an active account")

	// A state change that failed asks for nothing: a stale revision, and a
	// web server that refused the change.
	state("suspended")
	if code, _ := request("active", revision-1); code != 409 {
		t.Fatalf("a stale resume answered %d", code)
	}
	none("a resume at a stale revision")
	broker.mu.Lock()
	broker.changeErr = hostaccounts.ErrWebRejected
	broker.mu.Unlock()
	if code, _ := request("active", revision); code != 422 {
		t.Fatalf("a refused resume answered %d", code)
	}
	none("a resume the web server refused")
	broker.mu.Lock()
	broker.changeErr = nil
	broker.mu.Unlock()

	// Not served once resumed: nothing is asked for. The state change's
	// answer does not say the site folder changed; the account list does.
	for name, edit := range map[string]func(*hostaccounts.Account){
		"its site folder changed": func(a *hostaccounts.Account) { a.SiteFolderChanged = true },
		"its PHP is off":          func(a *hostaccounts.Account) { a.Web = hostaccounts.WebState{} },
	} {
		broker.change(site.AccountID, edit)
		state("active")
		none("a resume of an account whose " + name)
		broker.change(site.AccountID, func(a *hostaccounts.Account) {
			a.SiteFolderChanged, a.Web = false, hostaccounts.WebState{PHPVersion: "8.3"}
		})
		state("suspended")
	}

	// The account list could not be read before the resume: the resume
	// still happens, and the renewal check asks for the certificate later.
	broker.mu.Lock()
	broker.listErr = errors.New("broker busy")
	broker.mu.Unlock()
	state("active")
	none("a resume without the account list")
	if got := refreshes(); len(got) != 1 {
		t.Fatalf("refreshes %+v", got)
	}
}

// Without certificates set up, a resume on the Hosting accounts screen
// reads no account list first and asks for nothing.
func TestResumingAnAccountWithoutCertificatesReadsNoList(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	f.handler = New(Options{Operator: f.manager, Accounts: broker, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	path := "/api/v1/accounts/" + site.AccountID + "/state"
	revision := site.Revision
	broker.mu.Lock()
	lists := broker.lists
	broker.mu.Unlock()
	for _, to := range []string{"suspended", "active"} {
		w := websiteRequest(f.handler, "POST", path, map[string]any{"state": to, "expected_revision": revision, "reason": "billing"}, cookie, csrf)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", to, w.Code, w.Body.String())
		}
		revision++
	}
	broker.mu.Lock()
	defer broker.mu.Unlock()
	if broker.lists != lists {
		t.Fatalf("the account list was read %d times", broker.lists-lists)
	}
}
