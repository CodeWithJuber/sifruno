package hostaccounts

import (
	"context"
	"crypto/elliptic"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type fakeMailTLS struct {
	file              []byte
	off               bool
	failWrite, failUp bool
	writes, reloads   int
}

func (f *fakeMailTLS) Read() ([]byte, error) {
	if f.off {
		return nil, ErrEmailOff
	}
	return append([]byte(nil), f.file...), nil
}

func (f *fakeMailTLS) Write(b []byte) error {
	f.writes++
	if f.failWrite {
		return ErrUnavailable
	}
	f.file = append([]byte(nil), b...)
	return nil
}

func (f *fakeMailTLS) Reload(context.Context) error {
	f.reloads++
	if f.failUp {
		return ErrUnavailable
	}
	return nil
}

// mailCertificateClient is the panel's client against the broker's own
// handler, over HTTP as it runs.
func mailCertificateClient(t *testing.T, f *fakeMailTLS) (*store, *client) {
	t.Helper()
	s := &store{}
	if f != nil {
		s.mailTLS.system = f
	}
	server := httptest.NewServer(handler(s))
	t.Cleanup(server.Close)
	base, _ := url.Parse(server.URL)
	h := &http.Client{Transport: previewRoundTrip(func(r *http.Request) (*http.Response, error) {
		r.URL.Scheme, r.URL.Host = base.Scheme, base.Host
		return http.DefaultTransport.RoundTrip(r)
	})}
	return s, &client{configured: true, http: h, slow: h, long: h}
}

func mailPair(c testChain, t *testing.T) []byte {
	return []byte(c.certPEM() + string(pkcs8PEM(t, c.key)))
}

func TestMailCertificateReplacesOnlyForItsHost(t *testing.T) {
	ctx := context.Background()
	old, next := newTestChain(t, "mail.example.com"), newTestChain(t, "mail.example.com")
	f := &fakeMailTLS{file: mailPair(old, t)}
	_, c := mailCertificateClient(t, f)
	got, err := c.MailCertificate(ctx)
	if err != nil || !got.Available || got.Host != "mail.example.com" || got.Fingerprint != fingerprintOf(old.leaf) || got.SelfSigned || got.NotAfter != old.leaf.NotAfter.Unix() {
		t.Fatalf("read %+v, %v", got, err)
	}
	in := next.input(t, 1)
	res, err := c.SetMailCertificate(ctx, MailCertificateInput{in.CertPEM, in.KeyPEM}, "panel certificates")
	if err != nil || !res.Reloaded || res.Certificate.Fingerprint != fingerprintOf(next.leaf) || f.writes != 1 || f.reloads != 1 {
		t.Fatalf("set %+v, %v (%d writes, %d reloads)", res, err, f.writes, f.reloads)
	}
	if !strings.HasPrefix(string(f.file), "-----BEGIN CERTIFICATE-----") || strings.Count(string(f.file), "PRIVATE KEY-----") != 2 {
		t.Fatal("the file is not the chain and then its key")
	}

	other, both := newTestChain(t, "mail.example.net"), newTestChainFor(t, "mail.example.com", "www.example.com")
	for name, chain := range map[string]testChain{"another host": other, "a name more": both} {
		in := chain.input(t, 1)
		if _, err := c.SetMailCertificate(ctx, MailCertificateInput{in.CertPEM, in.KeyPEM}, "panel certificates"); !errors.Is(err, ErrCertificateRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := c.SetMailCertificate(ctx, MailCertificateInput{in.CertPEM, other.input(t, 1).KeyPEM}, "panel certificates"); !errors.Is(err, ErrInvalid) {
		t.Errorf("another certificate's key: %v", err)
	}
	if _, err := c.SetMailCertificate(ctx, MailCertificateInput{in.CertPEM, in.KeyPEM}, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("no actor: %v", err)
	}
	if f.writes != 1 {
		t.Fatalf("a refused certificate was written (%d writes)", f.writes)
	}
}

func TestMailCertificateReloadIsTriedAgain(t *testing.T) {
	ctx := context.Background()
	next := newTestChain(t, "mail.example.com")
	f := &fakeMailTLS{file: mailPair(newTestChain(t, "mail.example.com"), t), failUp: true}
	_, c := mailCertificateClient(t, f)
	in := next.input(t, 1)
	res, err := c.SetMailCertificate(ctx, MailCertificateInput{in.CertPEM, in.KeyPEM}, "panel certificates")
	if err != nil || res.Reloaded || res.Certificate.Fingerprint != fingerprintOf(next.leaf) {
		t.Fatalf("set while the mail server is silent: %+v, %v", res, err)
	}
	if _, err := c.MailCertificate(ctx); err != nil || f.reloads != 2 {
		t.Fatalf("a read did not try the reload again: %v (%d)", err, f.reloads)
	}
	f.failUp = false
	for range 3 {
		if _, err := c.MailCertificate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if f.reloads != 3 {
		t.Fatalf("%d reloads, want one more and then none", f.reloads)
	}
}

func TestMailCertificateOffAndUnreadable(t *testing.T) {
	ctx := context.Background()
	in := newTestChain(t, "mail.example.com").input(t, 1)
	for name, f := range map[string]*fakeMailTLS{"no system": nil, "no mail server": {off: true}} {
		_, c := mailCertificateClient(t, f)
		if got, err := c.MailCertificate(ctx); err != nil || got != (MailCertificate{}) {
			t.Errorf("%s: read %+v, %v", name, got, err)
		}
		if _, err := c.SetMailCertificate(ctx, MailCertificateInput{in.CertPEM, in.KeyPEM}, "panel certificates"); !errors.Is(err, ErrEmailOff) {
			t.Errorf("%s: set %v", name, err)
		}
	}
	// A file this broker or the installer did not write is not guessed at.
	for name, file := range map[string][]byte{
		"empty": nil, "not PEM": []byte("hello"), "the key first": pkcs8PEM(t, newTestChain(t, "mail.example.com").key),
		"two names": mailPair(newTestChainFor(t, "mail.example.com", "mail.example.net"), t),
	} {
		f := &fakeMailTLS{file: file}
		_, c := mailCertificateClient(t, f)
		if _, err := c.MailCertificate(ctx); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: read %v", name, err)
		}
		if _, err := c.SetMailCertificate(ctx, MailCertificateInput{in.CertPEM, in.KeyPEM}, "panel certificates"); !errors.Is(err, ErrUnavailable) || f.writes != 0 {
			t.Errorf("%s: set %v (%d writes)", name, err, f.writes)
		}
	}
	f := &fakeMailTLS{file: mailPair(newTestChain(t, "mail.example.com"), t), failWrite: true}
	_, c := mailCertificateClient(t, f)
	if _, err := c.SetMailCertificate(ctx, MailCertificateInput{in.CertPEM, in.KeyPEM}, "panel certificates"); !errors.Is(err, ErrUnavailable) || f.reloads != 0 {
		t.Errorf("a failed write: %v (%d reloads)", err, f.reloads)
	}
}

func TestMailCertificateRefusesOneNotValidNow(t *testing.T) {
	issuer, key := newTestIssuer(t, "Test root", nil), newTestKey(t, elliptic.P256())
	f := &fakeMailTLS{file: mailPair(newTestChain(t, "mail.example.com"), t)}
	_, c := mailCertificateClient(t, f)
	for name, spec := range map[string]leafSpec{
		"expired": {dns: []string{"mail.example.com"}, key: key, notBefore: time.Now().Add(-48 * time.Hour), notAfter: time.Now().Add(-time.Hour)},
		"not yet": {dns: []string{"mail.example.com"}, key: key, notBefore: time.Now().Add(time.Hour), notAfter: time.Now().Add(48 * time.Hour)},
	} {
		_, certPEM := issuer.leaf(t, spec)
		if _, err := c.SetMailCertificate(context.Background(), MailCertificateInput{string(certPEM), string(pkcs8PEM(t, key))}, "panel certificates"); !errors.Is(err, ErrCertificateRejected) || f.writes != 0 {
			t.Errorf("%s: %v (%d writes)", name, err, f.writes)
		}
	}
}
