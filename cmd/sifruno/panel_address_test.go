package main

import (
	"slices"
	"testing"
	"time"

	"sifruno/internal/api"
	"sifruno/internal/panelcert"
)

// The Panel address page names why the panel asks Let's Encrypt for no
// certificate of its own by a code (api.PanelNo...), the startup line by
// the same reason in words.
func TestPanelLetsEncryptWhyCodes(t *testing.T) {
	hosts := []string{"panel.203-0-113-9.sslip.io", "203.0.113.9"}
	for name, tc := range map[string]struct {
		hosts      []string
		selfSigned bool
		email      string
		websites   bool
		names      []string
		why        string
	}{
		"asks":             {hosts, true, "admin@hostname.dev", true, []string{"panel.203-0-113-9.sslip.io"}, ""},
		"operator files":   {hosts, false, "admin@hostname.dev", true, nil, ""},
		"an IP only":       {[]string{"203.0.113.9"}, true, "admin@hostname.dev", true, nil, api.PanelNoPublicName},
		"no email":         {hosts, true, "", true, nil, api.PanelNoContactEmail},
		"no broker":        {hosts, true, "admin@hostname.dev", false, nil, api.PanelNoWebsiteCertificates},
		"no public, email": {[]string{"panel.test"}, true, "", false, nil, api.PanelNoPublicName},
	} {
		names, why := panelLetsEncryptWhy(tc.hosts, tc.selfSigned, tc.email, tc.websites)
		if !slices.Equal(names, tc.names) || why != tc.why {
			t.Errorf("%s: names %q, why %q", name, names, why)
		}
		// The startup line's words are the same reason.
		_, line := panelLetsEncrypt(tc.hosts, tc.selfSigned, tc.email, tc.websites)
		if (line == "") != (why == "") || line != panelWhyNotLine[why] {
			t.Errorf("%s: line %q for %q", name, line, why)
		}
	}
}

// What main hands the Panel address page: the loopback address always; with
// an HTTPS listener its names, addresses and the listener's certificate,
// never its key; and the panel's Let's Encrypt certificate, read live, or
// why there is none.
func TestPanelAddressOf(t *testing.T) {
	loopbackOnly := panelAddressOf("127.0.0.1:8080", "", nil, panelcert.Result{}, nil, "")
	if loopbackOnly.Loopback != "http://127.0.0.1:8080" || loopbackOnly.HTTPSListen != "" || loopbackOnly.Names != nil || loopbackOnly.LetsEncrypt != nil {
		t.Fatalf("no HTTPS: %+v", loopbackOnly)
	}

	state := t.TempDir()
	now := time.Now()
	hosts := []string{"panel.203-0-113-9.sslip.io", "203.0.113.9"}
	cert, err := panelcert.Load(state, "", "", hosts, now)
	if err != nil {
		t.Fatal(err)
	}
	selfSigned := panelAddressOf("127.0.0.1:8080", "0.0.0.0:8443", hosts, cert, nil, api.PanelNoContactEmail)
	if selfSigned.HTTPSListen != "0.0.0.0:8443" || !slices.Equal(selfSigned.Names, hosts) || !slices.Equal(selfSigned.Addresses, []string{"https://panel.203-0-113-9.sslip.io:8443", "https://203.0.113.9:8443"}) {
		t.Fatalf("self-signed: %+v", selfSigned)
	}
	if selfSigned.Certificate.Operator || !selfSigned.Certificate.NotAfter.Equal(cert.NotAfter) || selfSigned.Certificate.Fingerprint != cert.Fingerprint || selfSigned.WhyNotLetsEncrypt != api.PanelNoContactEmail || selfSigned.LetsEncrypt != nil {
		t.Fatalf("self-signed certificate: %+v", selfSigned)
	}

	issued, err := panelcert.OpenIssued(state, panelcert.PublicNames(hosts), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	withLetsEncrypt := panelAddressOf("127.0.0.1:8080", "0.0.0.0:443", hosts, cert, issued, "")
	if withLetsEncrypt.LetsEncrypt == nil || withLetsEncrypt.WhyNotLetsEncrypt != "" || withLetsEncrypt.Addresses[0] != "https://panel.203-0-113-9.sslip.io" {
		t.Fatalf("Let's Encrypt: %+v", withLetsEncrypt)
	}
	if s := withLetsEncrypt.LetsEncrypt.Status(); !slices.Equal(s.Names, []string{"panel.203-0-113-9.sslip.io"}) || !s.NotAfter.IsZero() {
		t.Fatalf("Let's Encrypt status: %+v", s)
	}

	// An operator's own file.
	operatorCert := cert
	operatorCert.SelfSigned = false
	operator := panelAddressOf("127.0.0.1:8080", "0.0.0.0:8443", hosts, operatorCert, nil, "")
	if !operator.Certificate.Operator || operator.LetsEncrypt != nil || operator.WhyNotLetsEncrypt != "" {
		t.Fatalf("operator: %+v", operator)
	}
}
