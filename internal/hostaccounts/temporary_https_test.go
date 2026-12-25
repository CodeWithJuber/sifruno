package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/olsweb"
)

func temporaryInput(r record) TemporaryHTTPSInput {
	return TemporaryHTTPSInput{ExpectedRevision: r.Account.Revision, Reason: "Moved without a certificate"}
}

func httpsListener(t *testing.T, sites []olsweb.Site) string {
	t.Helper()
	files, err := renderUnderHome(sites)
	if err != nil {
		t.Fatal(err)
	}
	server := string(files[olsweb.ServerConfigPath])
	start := strings.Index(server, "listener sifruno-https {")
	if start < 0 {
		return ""
	}
	return server[start:]
}

// TestTemporaryHTTPS: a live site with no certificate answers https with all
// its domains, while everything that reads the certificate still sees none;
// alias changes, suspend and resume follow it, and delete takes it out.
func TestTemporaryHTTPS(t *testing.T) {
	s, f := webStore(t)
	ctx := context.Background()
	live := liveFixture(t, s)
	id := live.Account.ID
	if httpsListener(t, f.sites) != "" {
		t.Fatal("an HTTPS listener before anything asked for one")
	}
	history := historyActions(t, s, id)

	got, err := s.setTemporaryHTTPS(ctx, id, temporaryInput(live), "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if !got.TemporaryHTTPS || got.Certificate != (CertificateState{}) || got.Revision != live.Account.Revision {
		t.Fatalf("answer: %+v", got)
	}
	site := siteOf(t, f.sites, id)
	if !site.ListenerTLS || site.AlwaysHTTPS || site.TLS.CertFile != "" || !strings.Contains(httpsListener(t, f.sites), "fixture.test") {
		t.Fatalf("site: %+v", site)
	}
	if a := listedAccount(t, s, id); !a.TemporaryHTTPS || a.Certificate != (CertificateState{}) {
		t.Fatalf("listed: %+v", a)
	}
	// Nothing on the account changed, so nothing is journaled and the
	// records still match their history, as a start checks.
	if after := historyActions(t, s, id); !slices.Equal(after, history) {
		t.Fatalf("history: %v", after)
	}
	if r := recordFor(t, s, id); !r.TemporaryHTTPS || r.TLS.installed() {
		t.Fatalf("record: %+v", r)
	}

	changed, err := s.setSiteDomains(ctx, id, domainsInput(recordFor(t, s, id), []string{"www.fixture.test"}), "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if https := httpsListener(t, f.sites); !strings.Contains(https, "fixture.test, www.fixture.test\n") {
		t.Fatalf("an added alias is not on https:\n%s", https)
	}

	suspended, err := s.setState(ctx, id, StateInput{State: "suspended", ExpectedRevision: changed.Account.Revision, Reason: "Suspend"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if site := siteOf(t, f.sites, id); !site.Suspended || !site.ListenerTLS {
		t.Fatalf("suspended: %+v", site)
	}
	if _, err := s.setTemporaryHTTPS(ctx, id, temporaryInput(recordFor(t, s, id)), "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("on a suspended site: %v", err)
	}
	resumed, err := s.setState(ctx, id, StateInput{State: "active", ExpectedRevision: suspended.Revision, Reason: "Resume"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if site := siteOf(t, f.sites, id); site.Suspended || !site.ListenerTLS {
		t.Fatalf("resumed: %+v", site)
	}

	if _, err := s.delete(ctx, id, DeleteInput{ExpectedRevision: resumed.Revision, Reason: "Remove"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if len(f.sites) != 0 {
		t.Fatalf("after delete: %+v", f.sites)
	}
}

// A real certificate takes over in the render that installs it, and the site
// is never given temporary https again.
func TestTemporaryHTTPSGivesWayToACertificate(t *testing.T) {
	s, f := webStore(t)
	ctx := context.Background()
	live := liveFixture(t, s)
	id := live.Account.ID
	if _, err := s.setTemporaryHTTPS(ctx, id, temporaryInput(live), "test operator"); err != nil {
		t.Fatal(err)
	}
	secured := securedFixture(t, s, recordFor(t, s, id))
	site := siteOf(t, f.sites, id)
	if site.ListenerTLS || !sameSiteTLS(site, "fixture.test", "www.fixture.test") || !site.AlwaysHTTPS {
		t.Fatalf("with a certificate: %+v", site)
	}
	if a := listedAccount(t, s, id); a.TemporaryHTTPS {
		t.Fatalf("listed: %+v", a)
	}
	if _, err := s.setTemporaryHTTPS(ctx, id, temporaryInput(secured), "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("over a certificate: %v", err)
	}
}

// A refused or failed install records nothing.
func TestTemporaryHTTPSRefused(t *testing.T) {
	s, f := webStore(t)
	ctx := context.Background()
	live := liveFixture(t, s)
	id := live.Account.ID
	for failure, want := range map[string]error{"sites-reject": ErrWebRejected, "sites": ErrUnavailable} {
		f.failure = failure
		if _, err := s.setTemporaryHTTPS(ctx, id, temporaryInput(live), "test operator"); !errors.Is(err, want) {
			t.Fatalf("%s: %v", failure, err)
		}
		f.failure = ""
		if r := recordFor(t, s, id); r.TemporaryHTTPS || r.Pending != nil {
			t.Fatalf("%s: record %+v", failure, r)
		}
	}
	stale := temporaryInput(live)
	stale.ExpectedRevision++
	for name, tc := range map[string]struct {
		id   string
		in   TemporaryHTTPSInput
		want error
	}{
		"stale":       {id, stale, ErrConflict},
		"no account":  {strings.Repeat("9", 32), temporaryInput(live), ErrNotFound},
		"bad id":      {"x", temporaryInput(live), ErrInvalid},
		"no reason":   {id, TemporaryHTTPSInput{ExpectedRevision: live.Account.Revision}, ErrInvalid},
		"no revision": {id, TemporaryHTTPSInput{Reason: "x"}, ErrInvalid},
	} {
		if _, err := s.setTemporaryHTTPS(ctx, tc.id, tc.in, "test operator"); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s.web = nil
	if _, err := s.setTemporaryHTTPS(ctx, id, temporaryInput(live), "test operator"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("without the web operation: %v", err)
	}
}

func TestTemporaryHTTPSHTTP(t *testing.T) {
	s, _ := webStore(t)
	live := liveFixture(t, s)
	post := func(body string) (int, string) {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+live.Account.ID+"/temporary-https", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler(s).ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	input := fmt.Sprintf(`"expected_revision":%d,"reason":"x"`, live.Account.Revision)
	// The broker takes no names: they are the record's.
	if code, out := post(`{"input":{` + input + `,"domains":["other.test"]},"actor":"test operator"}`); code != 400 {
		t.Fatalf("with names: %d %s", code, out)
	}
	if code, out := post(`{"input":{` + input + `},"actor":"test operator"}`); code != 200 || !strings.Contains(out, `"temporary_https":true`) {
		t.Fatalf("good: %d %s", code, out)
	}
	c := NewClient("").(TemporaryHTTPSService)
	if _, err := c.SetTemporaryHTTPS(context.Background(), "x", temporaryInput(live), "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("client: %v", err)
	}
}
