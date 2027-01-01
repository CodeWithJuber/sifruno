package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/acme"
	"sifruno/internal/hostaccounts"
)

// mailBroker is a broker with a mail certificate operation.
type mailBroker struct {
	hostaccounts.Service
	now       hostaccounts.MailCertificate
	err       error
	installed []hostaccounts.MailCertificateInput
	refuse    error
	silent    bool
}

func (b *mailBroker) MailCertificate(context.Context) (hostaccounts.MailCertificate, error) {
	return b.now, b.err
}

func (b *mailBroker) SetMailCertificate(_ context.Context, in hostaccounts.MailCertificateInput, actor string) (hostaccounts.MailCertificateResult, error) {
	if b.refuse != nil {
		return hostaccounts.MailCertificateResult{}, b.refuse
	}
	b.installed = append(b.installed, in)
	b.now.NotAfter, b.now.SelfSigned = time.Now().Add(90*24*time.Hour).Unix(), false
	return hostaccounts.MailCertificateResult{Certificate: b.now, Reloaded: !b.silent}, nil
}

type mailIssuer struct{ asked [][]string }

func (i *mailIssuer) Issue(_ context.Context, domains []string) (acme.Certificate, error) {
	i.asked = append(i.asked, domains)
	return acme.Certificate{ChainPEM: []byte("chain"), KeyPEM: []byte("key")}, nil
}

func newMailFixture(t *testing.T, b *mailBroker, host string) (*acme.Manager, *mailIssuer, *bytes.Buffer) {
	t.Helper()
	issuer, log := &mailIssuer{}, &bytes.Buffer{}
	websites, err := acme.NewManager(issuer, brokerInstaller{}, brokerSites{Service: b}, filepath.Join(t.TempDir(), "acme"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := mailCertificateManager(websites, b, host, filepath.Join(t.TempDir(), "mail", "acme"), log)
	if err != nil || m == nil {
		t.Fatalf("manager %v, %v (%s)", m, err, log)
	}
	return m, issuer, log
}

// The installer's self-signed certificate is replaced through the broker,
// and the one from Let's Encrypt is left alone until it is due.
func TestMailCertificateReplacesTheSelfSignedOne(t *testing.T) {
	ctx := context.Background()
	b := &mailBroker{now: hostaccounts.MailCertificate{Available: true, Host: "mail.hostname.dev", NotAfter: time.Now().Add(300 * 24 * time.Hour).Unix(), SelfSigned: true}}
	m, issuer, log := newMailFixture(t, b, " Mail.hostname.dev")
	site := &mailCertificate{broker: b, host: "mail.hostname.dev", log: log}
	refresh := func() {
		t.Helper()
		sites, err := site.Sites(ctx)
		if err != nil || len(sites) != 1 {
			t.Fatalf("sites %+v, %v", sites, err)
		}
		if err := m.Refresh(ctx, sites[0]); err != nil {
			t.Fatal(err)
		}
	}
	refresh()
	if len(issuer.asked) != 1 || strings.Join(issuer.asked[0], ",") != "mail.hostname.dev" || len(b.installed) != 1 || b.installed[0].CertPEM != "chain" || b.installed[0].KeyPEM != "key" {
		t.Fatalf("asked %q, installed %d", issuer.asked, len(b.installed))
	}
	if !strings.Contains(log.String(), "mail.hostname.dev now shows its Let's Encrypt certificate") {
		t.Fatalf("log %q", log)
	}
	refresh()
	if len(issuer.asked) != 1 {
		t.Fatalf("a certificate that is not due was asked for again: %q", issuer.asked)
	}
}

func TestMailCertificateSitesFollowTheMailServer(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		now  hostaccounts.MailCertificate
		want string
	}{
		"no mail server": {hostaccounts.MailCertificate{}, "this server has no mail server"},
		"another name":   {hostaccounts.MailCertificate{Available: true, Host: "mx.hostname.dev", NotAfter: 1}, "is for mx.hostname.dev and the panel was started with --mail-host mail.hostname.dev"},
	} {
		log := &bytes.Buffer{}
		m := &mailCertificate{broker: &mailBroker{now: tc.now}, host: "mail.hostname.dev", log: log}
		for range 2 {
			if sites, err := m.Sites(ctx); err != nil || len(sites) != 0 {
				t.Fatalf("%s: %+v, %v", name, sites, err)
			}
		}
		if strings.Count(log.String(), tc.want) != 1 {
			t.Errorf("%s: log %q", name, log)
		}
	}
	m := &mailCertificate{broker: &mailBroker{err: hostaccounts.ErrUnavailable}, host: "mail.hostname.dev", log: &bytes.Buffer{}}
	if _, err := m.Sites(ctx); !errors.Is(err, hostaccounts.ErrUnavailable) {
		t.Fatalf("an unreadable certificate: %v", err)
	}
}

func TestMailCertificateInstallSaysWhatHappened(t *testing.T) {
	ctx := context.Background()
	b, log := &mailBroker{silent: true}, &bytes.Buffer{}
	m := &mailCertificate{broker: b, host: "mail.hostname.dev", log: log}
	if _, until, err := m.Install(ctx, mailCertificateID, 0, []byte("chain"), []byte("key")); err != nil || until.IsZero() || !strings.Contains(log.String(), "did not say that it reads it now") {
		t.Fatalf("until %v, %v, log %q", until, err, log)
	}
	b.refuse = hostaccounts.ErrCertificateRejected
	if _, _, err := m.Install(ctx, mailCertificateID, 0, []byte("chain"), []byte("key")); !errors.Is(err, hostaccounts.ErrCertificateRejected) {
		t.Fatalf("refused: %v", err)
	}
	if _, _, err := m.Install(ctx, strings.Repeat("a", 32), 1, []byte("chain"), []byte("key")); err == nil || len(b.installed) != 1 {
		t.Fatal("a website's certificate was installed for the mail host")
	}
}

func TestMailCertificateManagerSaysWhyNot(t *testing.T) {
	websites, err := acme.NewManager(&mailIssuer{}, brokerInstaller{}, brokerSites{}, filepath.Join(t.TempDir(), "acme"))
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		certificates *acme.Manager
		broker       hostaccounts.Service
		host, want   string
	}{
		"a reserved name":    {websites, &mailBroker{}, "mail.example.com", "outside public DNS"},
		"no contact address": {nil, &mailBroker{}, "mail.hostname.dev", "only with --acme-email"},
		"an older broker":    {websites, struct{ hostaccounts.Service }{}, "mail.hostname.dev", "no mail certificate operation"},
	} {
		log := &bytes.Buffer{}
		m, err := mailCertificateManager(tc.certificates, tc.broker, tc.host, filepath.Join(t.TempDir(), "x"), log)
		if m != nil || err != nil || !strings.Contains(log.String(), tc.want) || strings.Count(log.String(), "\n") != 1 {
			t.Errorf("%s: %v, %v, log %q", name, m, err, log)
		}
	}
	for _, host := range []string{"", "203.0.113.9", "mail host", "mail.hostname.dev,panel.hostname.dev"} {
		if _, err := mailCertificateManager(websites, &mailBroker{}, host, filepath.Join(t.TempDir(), "x"), &bytes.Buffer{}); err == nil {
			t.Errorf("--mail-host %q was accepted", host)
		}
	}
}
