package panelcert

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/acme"
)

// The Panel address page asks the panel's Let's Encrypt certificate how it
// stands at each request (Status): the names it is asked for, the one in
// place if any (the names it covers, its end, from when the renewal check
// renews it, its SHA-256 fingerprint) and, when the request the panel made
// at start got none, when and why. A certificate installed later clears
// that.
func TestIssuedStatusFollowsTheCertificate(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	names := []string{panelName, "admin.hostname.dev"}
	i, err := OpenIssued(t.TempDir(), names, clock)
	if err != nil {
		t.Fatal(err)
	}
	pending := i.Status()
	if !slices.Equal(pending.Names, names) || pending.Covered != nil || !pending.NotAfter.IsZero() || !pending.RenewFrom.IsZero() || pending.Fingerprint != "" || pending.ForFirstName || !pending.FailedAt.IsZero() || pending.Failure != "" {
		t.Fatalf("before any certificate: %+v", pending)
	}
	// The status is a copy: changing it changes nothing in the panel.
	pending.Names[0] = "changed.example"
	if i.Status().Names[0] != panelName {
		t.Fatal("Status shares its names with the panel")
	}

	// The request at start got none: when and why are kept.
	certs := &certificatesFake{err: fmt.Errorf("%w: no such host", acme.ErrValidation)}
	var log bytes.Buffer
	i.Obtain(context.Background(), certs, &log)
	failed := i.Status()
	if !failed.FailedAt.Equal(now) || failed.Failure != acme.ReasonConnection || !failed.NotAfter.IsZero() {
		t.Fatalf("after a failed request: %+v (log %q)", failed, log.String())
	}

	// A certificate arrives (the renewal loop's next try): in place, and the
	// failure is gone.
	now = now.Add(6 * time.Hour)
	notAfter := now.Add(90 * 24 * time.Hour).Truncate(time.Second)
	chain, key := issue(t, []string{panelName}, now.Add(-time.Hour), notAfter)
	if _, _, err := i.Install(context.Background(), AccountID, 0, chain, key); err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(chain)
	sum := sha256.Sum256(block.Bytes)
	leaf, _ := x509.ParseCertificate(block.Bytes)
	in := i.Status()
	if !slices.Equal(in.Covered, leaf.DNSNames) || !slices.Equal(in.Covered, []string{panelName}) || !in.NotAfter.Equal(notAfter) || !in.ForFirstName || !in.FailedAt.IsZero() || in.Failure != "" {
		t.Fatalf("after the install: %+v", in)
	}
	// Renewed by the renewal check 30 days before it ends, as
	// internal/acme's renewBefore says.
	if !in.RenewFrom.Equal(notAfter.Add(-30 * 24 * time.Hour)) {
		t.Fatalf("renew from %v", in.RenewFrom)
	}
	if want := fingerprint(block.Bytes); in.Fingerprint != want || len(in.Fingerprint) != 95 || !strings.HasPrefix(in.Fingerprint, fmt.Sprintf("%02X:", sum[0])) {
		t.Fatalf("fingerprint %q, want %q", in.Fingerprint, want)
	}
	// Nothing in it is key material.
	keyLines := strings.Split(string(key), "\n")
	if shown := fmt.Sprintf("%+v", in); strings.Contains(shown, "PRIVATE KEY") || strings.Contains(shown, keyLines[1]) {
		t.Fatal("the status carries the key")
	}
}

// A request at start that the certificate authority answered without a
// reason the panel knows, or that ended without a certificate and without
// an error, is kept as "other"; a request a stop cut short is not kept.
func TestIssuedStatusKeepsOnlyARequestThatEnded(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	i, err := OpenIssued(t.TempDir(), []string{panelName}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	i.Obtain(context.Background(), &certificatesFake{}, &bytes.Buffer{})
	if s := i.Status(); s.Failure != acme.ReasonOther || !s.FailedAt.Equal(now) {
		t.Fatalf("no certificate and no error: %+v", s)
	}

	// The panel stops while the request runs: the name answered, so Obtain
	// asked, and the stop comes inside Refresh, which then answers an
	// error. Obtain's look at ctx after Refresh is what keeps it out.
	stopped, err := OpenIssued(t.TempDir(), []string{panelName}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	certs := &certificatesFake{err: fmt.Errorf("%w: %w", acme.ErrAuthority, context.Canceled), install: cancel}
	var log bytes.Buffer
	stopped.Obtain(ctx, certs, &log)
	if len(certs.refreshes) != 1 {
		t.Fatalf("asked %d times", len(certs.refreshes))
	}
	if s := stopped.Status(); s.Failure != "" || !s.FailedAt.IsZero() || log.Len() != 0 {
		t.Fatalf("a stopped request was kept: %+v (log %q)", s, log.String())
	}
}

// The installer renamed the panel: OpenIssued loads the certificate saved
// for its old names as it is, and GetCertificate serves it only at a name
// it covers, so the new first name gets the self-signed certificate.
// Status says so (ForFirstName), by the check GetCertificate makes, until
// a certificate for the names now is installed.
func TestIssuedStatusSaysWhenTheCertificateIsNotForTheFirstName(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	state := t.TempDir()
	before, err := OpenIssued(state, []string{"old.hostname.dev", "www.hostname.dev"}, clock)
	if err != nil {
		t.Fatal(err)
	}
	chain, key := issue(t, []string{"old.hostname.dev", "www.hostname.dev"}, now.Add(-time.Hour), now.Add(80*24*time.Hour))
	if _, _, err := before.Install(context.Background(), AccountID, 0, chain, key); err != nil {
		t.Fatal(err)
	}
	if s := before.Status(); !s.ForFirstName {
		t.Fatalf("an installed certificate is not for the first name: %+v", s)
	}

	renamed, err := OpenIssued(state, []string{"new.hostname.dev", "www.hostname.dev"}, clock)
	if err != nil {
		t.Fatal(err)
	}
	s := renamed.Status()
	if s.ForFirstName || !slices.Equal(s.Names, []string{"new.hostname.dev", "www.hostname.dev"}) || !slices.Equal(s.Covered, []string{"old.hostname.dev", "www.hostname.dev"}) || s.NotAfter.IsZero() || s.Fingerprint == "" {
		t.Fatalf("after the rename: %+v", s)
	}
	// As the listener serves it: the self-signed one at the first name, the
	// saved one at a name it still covers.
	for name, served := range map[string]bool{"new.hostname.dev": false, "www.hostname.dev": true} {
		if c, _ := renamed.GetCertificate(hello(name)); (c != nil) != served {
			t.Fatalf("%s: served %v", name, c != nil)
		}
	}
	if c, _ := renamed.GetCertificate(hello(s.Names[0])); (c != nil) != s.ForFirstName {
		t.Fatalf("Status says %v, GetCertificate serves %v", s.ForFirstName, c != nil)
	}

	// Obtain asks for the names now; without a certificate it stays so.
	certs := &certificatesFake{err: fmt.Errorf("%w: no such host", acme.ErrValidation)}
	var log bytes.Buffer
	renamed.Obtain(context.Background(), certs, &log)
	if len(certs.refreshes) != 1 || certs.refreshes[0].Domain != "new.hostname.dev" {
		t.Fatalf("asked %+v", certs.refreshes)
	}
	if s := renamed.Status(); s.ForFirstName || s.Failure != acme.ReasonConnection || !strings.Contains(log.String(), "keeps its self-signed certificate") {
		t.Fatalf("after a failed request: %+v (log %q)", s, log.String())
	}

	// The certificate for the names now arrives.
	chain, key = issue(t, []string{"new.hostname.dev", "www.hostname.dev"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	if _, _, err := renamed.Install(context.Background(), AccountID, 0, chain, key); err != nil {
		t.Fatal(err)
	}
	if s := renamed.Status(); !s.ForFirstName || !s.FailedAt.IsZero() || !slices.Equal(s.Covered, []string{"new.hostname.dev", "www.hostname.dev"}) {
		t.Fatalf("after the install: %+v", s)
	}
}

// The self-signed certificate is replaced when the panel starts with 30
// days or less left (Load); SelfSignedRenewFrom says from when.
func TestSelfSignedRenewFrom(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	state := t.TempDir()
	first, err := Load(state, "", "", []string{"203.0.113.9"}, now)
	if err != nil {
		t.Fatal(err)
	}
	from := SelfSignedRenewFrom(first.NotAfter)
	if !from.Equal(first.NotAfter.Add(-30 * 24 * time.Hour)) {
		t.Fatalf("renew from %v for an end of %v", from, first.NotAfter)
	}
	before, err := Load(state, "", "", []string{"203.0.113.9"}, from.Add(-time.Minute))
	if err != nil || before.Fingerprint != first.Fingerprint {
		t.Fatal("replaced before its renewal date")
	}
	after, err := Load(state, "", "", []string{"203.0.113.9"}, from.Add(time.Minute))
	if err != nil || after.Fingerprint == first.Fingerprint {
		t.Fatal("kept after its renewal date")
	}
}
