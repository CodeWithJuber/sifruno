package hostaccounts

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A request that waited behind other work until its time was over found
// nothing wrong: it is busy, not "recovery", which sends an admin to look for
// a fault. Nothing changes, and the next request is answered.
func TestWaitThatRanOutIsBusy(t *testing.T) {
	s, _, _ := setupStore(t)
	a := createFixture(t, s)
	log := captureRecoveryLog(t)
	over, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	suspend := StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Abuse"}
	for name, ask := range map[string]func() error{
		"list":   func() error { _, err := s.list(over); return err },
		"change": func() error { _, err := s.setState(over, a.ID, suspend, "test operator"); return err },
		"domains": func() error {
			_, err := s.siteDomains(over, a.ID)
			return err
		},
	} {
		if err := ask(); !errors.Is(err, ErrBusy) || !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrRecovery) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if said := log.String(); strings.Contains(said, "recovery") || !strings.Contains(said, "sifruno broker: busy: ") {
		t.Errorf("log: %q", said)
	}
	// Nobody waits for a cancelled request's answer, so its log stays clean.
	log.Reset()
	gone, leave := context.WithCancel(context.Background())
	leave()
	if _, err := s.list(gone); !errors.Is(err, ErrBusy) || log.Len() != 0 {
		t.Errorf("cancelled: %v, log %q", err, log.String())
	}
	if items, err := s.list(context.Background()); err != nil || len(items) != 1 || items[0] != a {
		t.Errorf("after: %v, %v", items, err)
	}
}

// A check's program stopped at its own limit is the same slow server; one that
// fails otherwise still needs somebody to look.
func TestCheckStoppedAtItsLimitIsBusy(t *testing.T) {
	s, f, _ := setupStore(t)
	a := createFixture(t, s)
	captureRecoveryLog(t)
	f.verifyErr = atStep("password lock and expiry", &commandError{program: "passwd", status: -1, stopped: true})
	if _, err := s.list(context.Background()); !errors.Is(err, ErrBusy) {
		t.Errorf("stopped: %v", err)
	}
	f.verifyErr = atStep("password lock and expiry", &commandError{program: "passwd", status: 1})
	if _, err := s.list(context.Background()); !errors.Is(err, ErrRecovery) || errors.Is(err, ErrBusy) {
		t.Errorf("failed: %v", err)
	}
	f.verifyErr = nil
	if items, err := s.list(context.Background()); err != nil || len(items) != 1 || items[0] != a {
		t.Errorf("after: %v, %v", items, err)
	}
}

// The panel reads it as its own answer, and the broker gives it while the panel
// still waits.
func TestBusyReachesTheClient(t *testing.T) {
	if wait := NewClient("").(*client).http.Timeout; requestTime > wait-2*time.Second {
		t.Errorf("a request has %s in the broker, and the panel waits %s", requestTime, wait)
	}
	c := &client{configured: true, http: &http.Client{Transport: previewRoundTrip(func(*http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		writeError(w, ErrBusy)
		if w.Code != 503 || strings.TrimSpace(w.Body.String()) != `{"error":"busy"}` {
			t.Errorf("answer: %d %s", w.Code, w.Body)
		}
		return w.Result(), nil
	})}}
	if _, err := c.List(context.Background()); !errors.Is(err, ErrBusy) || !errors.Is(err, ErrUnavailable) {
		t.Errorf("client: %v", err)
	}
}
