package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"sifruno/internal/acme"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/panelcert"
)

// mailCertificateID names the mail host's certificate in the certificate
// manager's records and log lines. A hosting account's ID is 32 hex
// characters, so it never takes this one.
const mailCertificateID = "mail"

// mailCertificateManager asks Let's Encrypt for the mail host's certificate
// and renews it, over certificates' authority account. Without one it
// answers nil and says in one line why the mail server keeps the
// self-signed certificate the installer made.
func mailCertificateManager(certificates *acme.Manager, broker hostaccounts.Service, host, dir string, log io.Writer) (*acme.Manager, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if !panelcert.ValidHost(host) || net.ParseIP(host) != nil {
		return nil, errors.New("--mail-host needs one host name, such as mail.example.com")
	}
	service, ok := broker.(hostaccounts.MailCertificateService)
	why := ""
	switch {
	case !slices.Equal(panelcert.PublicNames([]string{host}), []string{host}):
		why = "Let's Encrypt issues none for a name outside public DNS"
	case certificates == nil:
		why = "the panel asks Let's Encrypt for certificates only with --acme-email"
	case !ok:
		why = "the account broker client has no mail certificate operation"
	}
	if why != "" {
		fmt.Fprintf(log, "Mail certificate: %s keeps its self-signed certificate, which mail programs warn about: %s.\n", host, why)
		return nil, nil
	}
	m := &mailCertificate{broker: service, host: host, log: log}
	return certificates.Alongside(m, m, dir)
}

// mailCertificate is the mail host as the certificate manager sees it: one
// site whose certificate the broker holds. It is used by the manager's one
// loop alone.
type mailCertificate struct {
	broker hostaccounts.MailCertificateService
	host   string
	log    io.Writer
	said   string
}

// Sites is the mail host, with the certificate the broker reports for it; a
// self-signed one counts as none. There is no site while this server has no
// mail server, or one the installer set up under another name.
func (m *mailCertificate) Sites(ctx context.Context) ([]acme.Site, error) {
	c, err := m.broker.MailCertificate(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case !c.Available:
		m.say("this server has no mail server, so no certificate is asked for " + m.host)
		return nil, nil
	case c.Host != m.host:
		m.say(fmt.Sprintf("the mail server's certificate is for %s and the panel was started with --mail-host %s, so none is asked for; run install.sh again with --email and the right --mail-host", c.Host, m.host))
		return nil, nil
	}
	m.said = ""
	s := acme.Site{AccountID: mailCertificateID, Domain: m.host, Active: true}
	if !c.SelfSigned {
		s.Covered, s.NotAfter = []string{m.host}, time.Unix(c.NotAfter, 0)
	}
	return []acme.Site{s}, nil
}

// Install hands the certificate to the broker, which checks it again. The
// broker keeps no revision for it, so the revision answered is the one given.
func (m *mailCertificate) Install(ctx context.Context, id string, revision uint64, certPEM, keyPEM []byte) (uint64, time.Time, error) {
	if id != mailCertificateID {
		return 0, time.Time{}, errors.New("the certificate is not the mail host's")
	}
	res, err := m.broker.SetMailCertificate(ctx, hostaccounts.MailCertificateInput{CertPEM: string(certPEM), KeyPEM: string(keyPEM)}, "panel certificates")
	if err != nil {
		return 0, time.Time{}, err
	}
	until := time.Unix(res.Certificate.NotAfter, 0)
	if res.Reloaded {
		fmt.Fprintf(m.log, "Mail certificate: %s now shows its Let's Encrypt certificate, valid until %s.\n", m.host, until.UTC().Format(time.DateOnly))
	} else {
		fmt.Fprintf(m.log, "Mail certificate: the Let's Encrypt certificate for %s is saved, valid until %s, but the mail server did not say that it reads it now. It does at its next start, and the panel asks it again at the next renewal check.\n", m.host, until.UTC().Format(time.DateOnly))
	}
	return revision, until, nil
}

// say writes a line once, until it changes.
func (m *mailCertificate) say(line string) {
	if m.said != line {
		m.said = line
		fmt.Fprintf(m.log, "Mail certificate: %s.\n", line)
	}
}
