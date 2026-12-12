package api

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/panelcert"
	"sifruno/internal/version"
)

// Panel address (Settings): how people reach this panel, in plain words on
// the page. The panel's own names (--panel-host) and the HTTPS address it
// listens on (--https-listen), or that it answers on this server only; the
// certificate it serves there (Let's Encrypt's, a file the admin gave with
// --tls-cert, or its self-signed one, and why Let's Encrypt gave none), when
// that ends and when it is renewed. Read only: the names are set by the
// installer, and changing them from the panel would need a root broker
// operation that rewrites the panel's service. Admins only: a customer's
// session and an admin's viewing as a customer are refused (the customer
// table: adminOnly), and so is an API token (outside the token areas). It
// never answers key material or where a key is kept.

const panelAddressPath = "/api/v1/settings/panel-address"

func isPanelAddressPath(p string) bool { return p == panelAddressPath }

// Why the panel asks Let's Encrypt for no certificate of its own while it
// serves its self-signed one (cmd/sifruno, panelLetsEncryptWhy).
const (
	// No --panel-host name is a public DNS name: an IP address, or a name
	// such as panel.test, gets none.
	PanelNoPublicName = "no_public_name"
	// The panel was started without --acme-email.
	PanelNoContactEmail = "no_contact_email"
	// Website certificates are off (no --accounts-socket, or a broker
	// without the certificate operation), and with them the challenge
	// answer on port 80 the panel's request needs.
	PanelNoWebsiteCertificates = "no_website_certificates"
)

// PanelLetsEncrypt is the panel's own Let's Encrypt certificate
// (*panelcert.Issued), asked at each request.
type PanelLetsEncrypt interface {
	Status() panelcert.Status
}

// PanelAddress is how the panel was started, for the Panel address page.
// Everything but LetsEncrypt is fixed while the panel runs: the listener's
// certificate is loaded at start.
type PanelAddress struct {
	// Loopback is the panel's address on this server itself: http:// and
	// --listen. It always answers there.
	Loopback string
	// HTTPSListen is --https-listen; empty when the panel has no HTTPS
	// listener and answers on this server only. Names and Addresses are
	// its --panel-host names and the https:// address at each.
	HTTPSListen string
	Names       []string
	Addresses   []string
	// Certificate is the HTTPS listener's own certificate.
	Certificate PanelListenerCertificate
	// WhyNotLetsEncrypt is one of the PanelNo... reasons when the listener
	// serves its self-signed certificate and LetsEncrypt is nil.
	WhyNotLetsEncrypt string
	// LetsEncrypt is nil when the panel asks Let's Encrypt for no
	// certificate of its own.
	LetsEncrypt PanelLetsEncrypt
}

// PanelListenerCertificate is the HTTPS listener's own certificate: the
// admin's file (--tls-cert and --tls-key) or the self-signed one. No key.
type PanelListenerCertificate struct {
	Operator    bool
	NotAfter    time.Time
	Fingerprint string
}

// PanelAddressReport is the Panel address page.
type PanelAddressReport struct {
	Loopback string            `json:"loopback" doc:"The panel's address on this server itself (--listen), such as http://127.0.0.1:8080. It always answers there."`
	Release  string            `json:"release" doc:"The Sifruno release this server runs, such as v0.2.0, for the installer command; empty for a development build."`
	HTTPS    *PanelHTTPSReport `json:"https" doc:"The HTTPS listener; null when the panel has none (--https-listen) and answers on this server only."`
}

// PanelHTTPSReport is the HTTPS listener and the certificate it serves.
type PanelHTTPSReport struct {
	Listen            string                  `json:"listen" doc:"--https-listen, such as 0.0.0.0:8443."`
	Names             []string                `json:"names" doc:"The panel's names (--panel-host): DNS names and IP addresses."`
	Addresses         []string                `json:"addresses" doc:"The https:// address at each name."`
	Serves            string                  `json:"serves" enum:"lets_encrypt,operator,self_signed" doc:"The certificate the panel shows at its first name now: Let's Encrypt's once it is in place, that is, for that name and unexpired (at the names it covers; an IP address still gets the self-signed one), the admin's own file, or the self-signed one."`
	Certificate       PanelCertificateReport  `json:"certificate" doc:"The listener's own certificate: the admin's file, or the self-signed one, which also answers IP addresses and every name until Let's Encrypt's is in place."`
	WhyNotLetsEncrypt string                  `json:"why_not_lets_encrypt,omitempty" enum:"no_public_name,no_contact_email,no_website_certificates" doc:"Why the panel asks Let's Encrypt for none, when it serves its self-signed certificate and asks for none."`
	LetsEncrypt       *PanelLetsEncryptReport `json:"lets_encrypt" doc:"The panel's own Let's Encrypt certificate; null when the panel asks for none."`
}

// PanelCertificateReport is the listener's own certificate.
type PanelCertificateReport struct {
	Kind        string    `json:"kind" enum:"operator,self_signed" doc:"operator: the file the panel was started with (--tls-cert), which Sifruno does not renew; self_signed: the one the panel made."`
	NotAfter    time.Time `json:"not_after"`
	RenewFrom   time.Time `json:"renew_from,omitzero" doc:"Self-signed only: the panel makes a new one when it starts on or after this time (30 days before not_after)."`
	Fingerprint string    `json:"fingerprint_sha256" doc:"SHA-256 of the certificate, as browsers show it."`
}

// PanelLetsEncryptReport is the panel's Let's Encrypt certificate.
type PanelLetsEncryptReport struct {
	State       string                   `json:"state" enum:"in_place,pending,expired,other_names" doc:"in_place: the panel has one for its first name and serves it; pending: none yet; expired: the one it has ended, so the self-signed one answers; other_names: the one it has does not name its first name (it was saved before the installer renamed the panel), so the self-signed one answers there, the one it has only at a name it still covers, and the panel asks for one for its names now."`
	Names       []string                 `json:"names" doc:"The names it is asked for: the panel's public DNS names."`
	Covered     []string                 `json:"covered" doc:"The names the certificate the panel has covers; empty when it has none."`
	NotAfter    time.Time                `json:"not_after,omitzero"`
	RenewFrom   time.Time                `json:"renew_from,omitzero" doc:"The renewal check (2 minutes after start, then every 12 hours) renews it from this time, 30 days before not_after. Absent for other_names: the panel asks for one for its names now instead."`
	Fingerprint string                   `json:"fingerprint_sha256,omitempty"`
	LastFailure *PanelCertificateFailure `json:"last_failure" doc:"Why the panel's request at start got no certificate; null when it got one, has not finished, or a certificate was installed since."`
}

// PanelCertificateFailure is when and why a request got no certificate.
type PanelCertificateFailure struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason" doc:"contact, rate_limited, rejected_name, caa, dns, connection, elsewhere, no_answer, refused, install, too_soon or other (internal/acme, Reason)."`
}

type panelAddressOutput struct{ Body PanelAddressReport }

const panelAddressUnknown = "This panel was started without the details of how it is reached, so they cannot be shown. Restart Sifruno; if it keeps happening, check the Sifruno service log."

func registerPanelAddress(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-panel-address", Method: http.MethodGet, Path: panelAddressPath, SkipValidateParams: true,
		Summary:     "How people reach this panel, and the certificate it serves",
		Description: "Admins only: an admin's own session (a customer's answers 403, an API token 403). The panel's address on this server, its HTTPS listener and names (--https-listen, --panel-host), the certificate it serves there (Let's Encrypt's, the admin's own file, or the self-signed one and why Let's Encrypt gave none), when it ends and when it is renewed. Read at each request: the panel's Let's Encrypt certificate may arrive or renew while it runs. Never a key or where one is kept."},
		func(context.Context, *struct{}) (*panelAddressOutput, error) {
			if o.PanelAddress == nil {
				return nil, huma.Error503ServiceUnavailable(panelAddressUnknown)
			}
			return &panelAddressOutput{Body: panelAddressReport(*o.PanelAddress, time.Now())}, nil
		})
}

// panelAddressReport is the page for the panel as it was started, with its
// Let's Encrypt certificate as it is at now.
func panelAddressReport(p PanelAddress, now time.Time) PanelAddressReport {
	r := PanelAddressReport{Loopback: p.Loopback}
	if installed := version.Current(); installed.Release {
		r.Release = installed.Version
	}
	if p.HTTPSListen == "" {
		return r
	}
	h := &PanelHTTPSReport{Listen: p.HTTPSListen, Names: listOf(p.Names), Addresses: listOf(p.Addresses)}
	h.Certificate = PanelCertificateReport{Kind: "self_signed", NotAfter: p.Certificate.NotAfter, Fingerprint: p.Certificate.Fingerprint}
	if p.Certificate.Operator {
		h.Certificate.Kind = "operator"
	} else {
		h.Certificate.RenewFrom = panelcert.SelfSignedRenewFrom(p.Certificate.NotAfter)
	}
	h.Serves = h.Certificate.Kind
	switch {
	case p.LetsEncrypt != nil:
		s := p.LetsEncrypt.Status()
		le := &PanelLetsEncryptReport{Names: listOf(s.Names), Covered: listOf(s.Covered), NotAfter: s.NotAfter, RenewFrom: s.RenewFrom, Fingerprint: s.Fingerprint}
		switch {
		case s.NotAfter.IsZero():
			le.State = "pending"
		case !s.ForFirstName:
			// Saved for the names the panel had before the installer
			// renamed it: the listener serves it only at a name it still
			// covers, and it is not renewed.
			le.State = "other_names"
			le.RenewFrom = time.Time{}
		case !now.Before(s.NotAfter):
			le.State = "expired"
		default:
			le.State = "in_place"
			h.Serves = "lets_encrypt"
		}
		if !s.FailedAt.IsZero() {
			le.LastFailure = &PanelCertificateFailure{At: s.FailedAt, Reason: string(s.Failure)}
		}
		h.LetsEncrypt = le
	case !p.Certificate.Operator:
		h.WhyNotLetsEncrypt = p.WhyNotLetsEncrypt
	}
	r.HTTPS = h
	return r
}

// listOf answers a copy, [] rather than null for none.
func listOf(names []string) []string {
	if names == nil {
		return []string{}
	}
	return slices.Clone(names)
}
