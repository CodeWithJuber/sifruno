package hostaccounts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"
)

// The mail host's certificate (issue #158): what Stalwart shows a mail
// program on 465, 587 and 993, and another mail server on 25. The installer
// starts it self-signed; the panel gets one from Let's Encrypt and renews
// it, and asks the broker, by one of two operations on this one
// certificate, to read what is there or to replace it. It is one file, the
// chain first and then its key, so one rename replaces both. The only name
// a new one may carry is the name the present one has: the installer alone
// decides the mail host.

// MailCertificate is the certificate as it stands. Available is false when
// this server has no mail server. It holds no key material.
type MailCertificate struct {
	Available   bool   `json:"available"`
	Host        string `json:"host,omitempty"`
	NotAfter    int64  `json:"not_after,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	SelfSigned  bool   `json:"self_signed,omitempty"`
}

// MailCertificateInput is a chain, leaf first, and its key.
type MailCertificateInput struct {
	CertPEM string `json:"cert_pem"`
	KeyPEM  string `json:"key_pem"`
}

// MailCertificateResult is the certificate now in place. Reloaded is false
// when Stalwart did not confirm that it reads it now: it does at its next
// start, or once a later read here gets it to.
type MailCertificateResult struct {
	Certificate MailCertificate `json:"certificate"`
	Reloaded    bool            `json:"reloaded"`
}

// MailCertificateService is implemented by the client; the broker serves
// it from its store.
type MailCertificateService interface {
	MailCertificate(ctx context.Context) (MailCertificate, error)
	SetMailCertificate(ctx context.Context, in MailCertificateInput, actor string) (MailCertificateResult, error)
}

// mailTLSSystem is the certificate's file and Stalwart's reload. Read
// answers ErrEmailOff when this server has no mail server.
type mailTLSSystem interface {
	Read() ([]byte, error)
	Write(chainAndKey []byte) error
	Reload(ctx context.Context) error
}

// mailTLSState lets one operation run at a time. reloadDue is set while the
// file is newer than what Stalwart confirmed; a read tries again.
type mailTLSState struct {
	sync.Mutex
	system    mailTLSSystem
	reloadDue bool
}

func validMailCertificateInput(in MailCertificateInput, actor string) bool {
	return validText(actor, 120) && in.CertPEM != "" && in.KeyPEM != "" && len(in.CertPEM) <= maxCertificatePEM && len(in.KeyPEM) <= maxCertificatePEM
}

// valid is the client's check of an answer.
func (c MailCertificate) valid() bool {
	if !c.Available {
		return c == MailCertificate{}
	}
	return validDomain(c.Host) && c.NotAfter > 0 && certificateFingerprintPattern.MatchString(c.Fingerprint)
}

// readMailCertificate reads the file's first certificate. One that names
// anything but a single host is not the installer's or this broker's.
func readMailCertificate(chainAndKey []byte) (MailCertificate, error) {
	block, _ := pem.Decode(chainAndKey)
	if block == nil || block.Type != "CERTIFICATE" {
		return MailCertificate{}, ErrUnavailable
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil || len(leaf.DNSNames) != 1 || !validDomain(leaf.DNSNames[0]) {
		return MailCertificate{}, ErrUnavailable
	}
	sum := sha256.Sum256(leaf.Raw)
	return MailCertificate{Available: true, Host: leaf.DNSNames[0], NotAfter: leaf.NotAfter.Unix(), Fingerprint: hex.EncodeToString(sum[:]), SelfSigned: bytes.Equal(leaf.RawIssuer, leaf.RawSubject)}, nil
}

// mailCertificate reads the certificate in place, and gets Stalwart to read
// it too when an earlier change was not confirmed.
func (s *store) mailCertificate(ctx context.Context) (MailCertificate, error) {
	s.mailTLS.Lock()
	defer s.mailTLS.Unlock()
	c, err := s.mailCertificateInPlace()
	if err == nil && s.mailTLS.reloadDue && s.mailTLS.system.Reload(ctx) == nil {
		s.mailTLS.reloadDue = false
	}
	return c, err
}

func (s *store) mailCertificateInPlace() (MailCertificate, error) {
	if s.mailTLS.system == nil {
		return MailCertificate{}, nil
	}
	raw, err := s.mailTLS.system.Read()
	defer clear(raw)
	if errors.Is(err, ErrEmailOff) {
		return MailCertificate{}, nil
	}
	if err != nil {
		return MailCertificate{}, ErrUnavailable
	}
	return readMailCertificate(raw)
}

// setMailCertificate replaces the certificate. The chain and key are
// checked as a website's are (parseCertificate) and written in the form the
// broker encodes, never as sent; the leaf must name the mail host, only it,
// and be valid now. A reload Stalwart did not confirm is no failure: the
// file is in place, and an order for another certificate would not help.
// It changes no account, so the broker's log is its record.
func (s *store) setMailCertificate(ctx context.Context, in MailCertificateInput, actor string) (MailCertificateResult, error) {
	if !validMailCertificateInput(in, actor) {
		return MailCertificateResult{}, ErrInvalid
	}
	bundle, err := parseCertificate(in.CertPEM, in.KeyPEM)
	if err != nil {
		return MailCertificateResult{}, ErrInvalid
	}
	s.mailTLS.Lock()
	defer s.mailTLS.Unlock()
	now, err := s.mailCertificateInPlace()
	if err != nil {
		return MailCertificateResult{}, err
	}
	if !now.Available {
		return MailCertificateResult{}, ErrEmailOff
	}
	if err := bundle.fits([]string{now.Host}, now.Host, time.Now()); err != nil {
		return MailCertificateResult{}, err
	}
	data := slices.Concat(bundle.chainPEM, bundle.keyPEM)
	defer clear(data)
	if s.mailTLS.system.Write(data) != nil {
		return MailCertificateResult{}, ErrUnavailable
	}
	next, err := s.mailCertificateInPlace()
	if err != nil || next.Fingerprint != bundle.state.Fingerprint {
		return MailCertificateResult{}, ErrUnavailable
	}
	s.mailTLS.reloadDue = s.mailTLS.system.Reload(ctx) != nil
	if s.webmailWake != nil {
		s.webmailWake()
	}
	fmt.Fprintf(os.Stderr, "sifruno broker: the mail host's certificate was replaced (by %s): %s until %s, SHA-256 %s; read by the mail server: %t\n",
		actor, next.Host, time.Unix(next.NotAfter, 0).UTC().Format(time.DateOnly), next.Fingerprint, !s.mailTLS.reloadDue)
	return MailCertificateResult{Certificate: next, Reloaded: !s.mailTLS.reloadDue}, nil
}

// MailCertificate reads the mail host's certificate.
func (c *client) MailCertificate(ctx context.Context) (MailCertificate, error) {
	var out MailCertificate
	if err := c.send(ctx, c.http, "GET", "/v1/mail/certificate", nil, &out, maxResponseBytes); err != nil {
		return MailCertificate{}, err
	}
	if !out.valid() {
		return MailCertificate{}, ErrUnavailable
	}
	return out, nil
}

// SetMailCertificate asks the broker to replace it. ErrCertificateRejected
// means that the leaf names another host than the present one, or is not
// valid now.
func (c *client) SetMailCertificate(ctx context.Context, in MailCertificateInput, actor string) (MailCertificateResult, error) {
	if !validMailCertificateInput(in, actor) {
		return MailCertificateResult{}, ErrInvalid
	}
	var out MailCertificateResult
	err := c.exchange(ctx, c.http, "POST", "/v1/mail/certificate", struct {
		Input MailCertificateInput `json:"input"`
		Actor string               `json:"actor"`
	}{in, actor}, maxCertificateRequestBytes, &out, maxResponseBytes)
	if err != nil {
		return MailCertificateResult{}, err
	}
	if !out.Certificate.Available || !out.Certificate.valid() {
		return MailCertificateResult{}, ErrUnavailable
	}
	return out, nil
}
