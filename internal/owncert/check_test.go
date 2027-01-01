package owncert

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

type issued struct {
	cert *x509.Certificate
	pem  string
	key  crypto.Signer
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// issue makes a certificate from template, signed by parent (itself when
// nil), with key (a new P-256 key when nil).
func issue(t *testing.T, template *x509.Certificate, parent *issued, key crypto.Signer) issued {
	t.Helper()
	if key == nil {
		key = newKey(t)
	}
	if template.SerialNumber == nil {
		template.SerialNumber = big.NewInt(time.Now().UnixNano())
	}
	if template.NotBefore.IsZero() {
		template.NotBefore = now.Add(-24 * time.Hour)
	}
	if template.NotAfter.IsZero() {
		template.NotAfter = now.Add(90 * 24 * time.Hour)
	}
	signer, parentCert := key, template
	if parent != nil {
		signer, parentCert = parent.key, parent.cert
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parentCert, key.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return issued{cert: c, pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), key: key}
}

func ca(t *testing.T, name string, parent *issued) issued {
	return issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}, parent, nil)
}

func leafFor(t *testing.T, parent issued, names ...string) issued {
	return issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: names[0]}, DNSNames: names, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}, &parent, nil)
}

func keyPEM(t *testing.T, key crypto.Signer) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

var site = []string{"example.test", "www.example.test", "shop.example.test"}

func pool(certs ...issued) *x509.CertPool {
	p := x509.NewCertPool()
	for _, c := range certs {
		p.AddCert(c.cert)
	}
	return p
}

func TestCheckAcceptsAChainInAnyOrder(t *testing.T) {
	root := ca(t, "Example Root", nil)
	inter := ca(t, "Example Issuing CA", &root)
	leaf := leafFor(t, inter, "example.test", "www.example.test")
	// Reversed, with openssl's lines around the blocks.
	text := "subject=CN = Example Issuing CA\n" + inter.pem + "\nsubject=CN = example.test\n" + leaf.pem
	got, r := Check(text, keyPEM(t, leaf.key), site, "example.test", pool(root), now)
	if r != nil {
		t.Fatalf("refused: %v", r)
	}
	if !got.Trusted || got.Issuer != "Example Issuing CA" || strings.Join(got.Names, ",") != "example.test,www.example.test" {
		t.Fatalf("got %+v", got)
	}
	// Leaf first, then the intermediate; the root is not in the text and
	// not added.
	want := leaf.pem + inter.pem
	if got.ChainPEM != want {
		t.Fatalf("chain:\n%s\nwant:\n%s", got.ChainPEM, want)
	}
	if !strings.HasPrefix(string(got.KeyPEM), "-----BEGIN PRIVATE KEY-----") || len(got.Fingerprint) != 64 {
		t.Fatalf("key or fingerprint: %q %q", got.KeyPEM[:20], got.Fingerprint)
	}
}

func TestCheckLeavesOutAnIncludedRoot(t *testing.T) {
	// A person's own authority: the root is in the text, and no trust store
	// knows it. Installed, and not trusted.
	root := ca(t, "Own Root", nil)
	leaf := leafFor(t, root, "example.test")
	got, r := Check(root.pem+leaf.pem, keyPEM(t, leaf.key), site, "example.test", x509.NewCertPool(), now)
	if r != nil {
		t.Fatalf("refused: %v", r)
	}
	if got.Trusted || got.ChainPEM != leaf.pem {
		t.Fatalf("trusted %v, chain %q", got.Trusted, got.ChainPEM)
	}
}

func TestCheckRefusals(t *testing.T) {
	root := ca(t, "Example Root", nil)
	inter := ca(t, "Example Issuing CA", &root)
	leaf := leafFor(t, inter, "example.test", "www.example.test")
	key := keyPEM(t, leaf.key)
	other := leafFor(t, inter, "other.test")
	unrelated := ca(t, "Unrelated CA", nil)
	wildcard := leafFor(t, inter, "example.test", "*.example.test")
	extra := leafFor(t, inter, "example.test", "mail.example.test", "cdn.example.test")
	expired := issue(t, &x509.Certificate{DNSNames: []string{"example.test"}, NotBefore: now.Add(-100 * 24 * time.Hour), NotAfter: now.Add(-time.Hour)}, &inter, nil)
	future := issue(t, &x509.Certificate{DNSNames: []string{"example.test"}, NotBefore: now.Add(24 * time.Hour)}, &inter, nil)
	selfSignedLeaf := issue(t, &x509.Certificate{DNSNames: []string{"example.test"}}, nil, nil)
	clientOnly := issue(t, &x509.Certificate{DNSNames: []string{"example.test"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, &inter, nil)
	withIP := issue(t, &x509.Certificate{DNSNames: []string{"example.test"}, IPAddresses: []net.IP{net.ParseIP("192.0.2.10")}}, &inter, nil)
	smallRSA, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	rsaLeaf := issue(t, &x509.Certificate{DNSNames: []string{"example.test"}}, &inter, smallRSA)
	_, edKey, _ := ed25519.GenerateKey(rand.Reader)
	roots := pool(root)
	cases := []struct {
		name, chain, key, code string
	}{
		{"no certificate", "", key, "missing"},
		{"no key", leaf.pem + inter.pem, "", "missing"},
		{"key in the certificate box", key, key, "swapped"},
		{"certificate in the key box", leaf.pem + inter.pem, leaf.pem, "swapped"},
		{"not PEM", "hello", key, "form"},
		{"a broken block", leaf.pem + "-----BEGIN CERTIFICATE-----\nAAAA\n", key, "form"},
		{"too large", strings.Repeat("x", MaxPEM+1), key, "too_large"},
		{"authorities only", inter.pem + root.pem, key, "no_leaf"},
		{"two website certificates", leaf.pem + other.pem + inter.pem, key, "two_leaves"},
		{"a certificate off the chain", leaf.pem + inter.pem + unrelated.pem, key, "not_chain"},
		{"self-signed", selfSignedLeaf.pem, keyPEM(t, selfSignedLeaf.key), "self_signed"},
		{"expired", expired.pem + inter.pem, keyPEM(t, expired.key), "expired"},
		{"not yet valid", future.pem + inter.pem, keyPEM(t, future.key), "not_yet_valid"},
		{"intermediate missing", leaf.pem, key, "incomplete"},
		{"not for websites", clientOnly.pem + inter.pem, keyPEM(t, clientOnly.key), "not_for_websites"},
		{"an IP address", withIP.pem + inter.pem, keyPEM(t, withIP.key), "not_a_domain"},
		{"a wildcard", wildcard.pem + inter.pem, keyPEM(t, wildcard.key), "wildcard"},
		{"another domain", other.pem + inter.pem, keyPEM(t, other.key), "other_domain"},
		{"names the website does not have", extra.pem + inter.pem, keyPEM(t, extra.key), "extra_name"},
		{"key of another certificate", leaf.pem + inter.pem, keyPEM(t, other.key), "key_mismatch"},
		{"key not PEM", leaf.pem + inter.pem, "-----BEGIN PRIVATE KEY-----\nnope\n-----END PRIVATE KEY-----\n", "key_form"},
		{"key with a passphrase", leaf.pem + inter.pem, "-----BEGIN ENCRYPTED PRIVATE KEY-----\nAAAA\n-----END ENCRYPTED PRIVATE KEY-----\n", "key_encrypted"},
		{"small RSA key", rsaLeaf.pem + inter.pem, keyPEM(t, smallRSA), "key_kind"},
		{"ed25519 key", leaf.pem + inter.pem, keyPEM(t, edKey), "key_kind"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, r := Check(c.chain, c.key, site, "example.test", roots, now)
			if r == nil || r.Code != c.code {
				t.Fatalf("got %+v, want code %s", r, c.code)
			}
			if strings.Contains(r.Why, "PRIVATE KEY") || strings.Contains(r.Why, "MII") || r.Why == "" {
				t.Fatalf("refusal words: %q", r.Why)
			}
		})
	}
}

func TestCheckSaysWhichNamesToAdd(t *testing.T) {
	root := ca(t, "Example Root", nil)
	leaf := leafFor(t, root, "example.test", "blog.example.test")
	_, r := Check(leaf.pem+root.pem, keyPEM(t, leaf.key), site, "example.test", pool(root), now)
	if r == nil || !strings.Contains(r.Why, "blog.example.test") || !strings.Contains(r.Why, "Add it to the website") {
		t.Fatalf("got %+v", r)
	}
	_, r = Check(leaf.pem+root.pem, keyPEM(t, leaf.key), site, "shop.example.test", pool(root), now)
	if r == nil || r.Code != "other_domain" || !strings.Contains(r.Why, "not for shop.example.test") {
		t.Fatalf("got %+v", r)
	}
}
