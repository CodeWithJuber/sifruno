// Package owncert keeps what the panel knows of the certificates people
// install on their websites themselves: one they bought elsewhere, or got
// from their own authority. Check reads the pasted certificate chain and
// private key and says in plain words what is wrong with them, before the
// account broker's certificate operation checks them again and installs
// them (hostaccounts.CertificateService). Store keeps which installed
// certificate is a website's own, by its leaf's fingerprint, so the
// panel's certificate manager leaves it alone. Nothing here runs as root,
// and the private key is never kept, logged or answered.
package owncert

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxPEM is the largest certificate text and the largest key text, as the
// account broker takes them.
const MaxPEM = 64 << 10

// maxServed is the longest chain the account broker installs, the leaf
// and its intermediates; the root is left out.
const maxServed = 4

// maxBlocks bounds how many certificates the text may hold before any is
// parsed.
const maxBlocks = 8

// Certificate is a checked chain in the form the account broker installs:
// the leaf first, then the intermediates of its path to its authority,
// the root left out, each re-encoded from its DER. KeyPEM is the key as
// PKCS #8; the caller clears it once the broker has it.
type Certificate struct {
	ChainPEM    string
	KeyPEM      []byte
	Fingerprint string // SHA-256 of the leaf DER, lowercase hex, as the broker names it
	Names       []string
	Issuer      string
	NotBefore   time.Time
	NotAfter    time.Time
	// Trusted says this system's trust store vouches for the chain, as
	// visitors' browsers do. False for a chain that ends at a root the
	// person included: their own authority, which browsers warn about
	// unless the visitor's device trusts it.
	Trusted bool
}

// Refusal is why a certificate cannot be installed: a code and plain
// words that never quote the key.
type Refusal struct {
	Code string
	Why  string
}

func (r *Refusal) Error() string { return r.Why }

func refuse(code, why string) (Certificate, *Refusal) {
	return Certificate{}, &Refusal{Code: code, Why: why}
}

// Check reads a certificate chain and its private key for a website whose
// main domain is primary and whose domains are domains (primary among
// them). The chain may come in any order and with text around its blocks,
// such as the lines openssl prints; the certificates must form one path
// from the website's certificate to its authority. roots is the trust
// store to check against; nil is this system's. It refuses, in this order:
// text too large, a key pasted as the certificate or the other way round,
// text that is not PEM certificates, no website certificate or more than
// one, a certificate not on the path, a self-signed website certificate,
// a certificate not valid now, a chain this server cannot complete, a
// chain longer than the broker installs, a certificate not for websites,
// names the website cannot use, and a key that cannot be read, is
// protected with a passphrase, is not of a kind the broker installs, or
// is not the certificate's.
func Check(chainText, keyText string, domains []string, primary string, roots *x509.CertPool, now time.Time) (Certificate, *Refusal) {
	switch {
	case strings.TrimSpace(chainText) == "":
		return refuse("missing", "Paste the certificate: the text that starts with -----BEGIN CERTIFICATE-----.")
	case strings.TrimSpace(keyText) == "":
		return refuse("missing", "Paste the private key: the text from its -----BEGIN line to its -----END line, which your certificate provider or your own computer made with the certificate request.")
	case len(chainText) > MaxPEM:
		return refuse("too_large", "The certificate text is larger than 64 KB. Paste only your certificate and its authority's certificates.")
	case len(keyText) > MaxPEM:
		return refuse("too_large", "The private key text is larger than 64 KB. Paste only the private key.")
	case strings.Contains(chainText, "PRIVATE KEY"):
		return refuse("swapped", "The certificate box holds a private key. Put the private key in its own box, and only certificates in the certificate box.")
	case strings.Contains(keyText, "BEGIN CERTIFICATE"):
		return refuse("swapped", "The private key box holds a certificate. Put the certificate in the certificate box, and only the private key in its own box.")
	}
	certs, ok := readCertificates(chainText)
	if !ok {
		return refuse("form", "The certificate could not be read. Paste it in PEM form: each certificate from its -----BEGIN CERTIFICATE----- line to its -----END CERTIFICATE----- line, unchanged.")
	}
	var leaves []*x509.Certificate
	for _, c := range certs {
		if !(c.BasicConstraintsValid && c.IsCA) {
			leaves = append(leaves, c)
		}
	}
	switch {
	case len(leaves) == 0:
		return refuse("no_leaf", "The text holds only authority certificates, not the website's own certificate. Paste the certificate issued for "+primary+" first.")
	case len(leaves) > 1:
		return refuse("two_leaves", "The text holds more than one website certificate. Paste only the one for "+primary+", then its authority's certificates.")
	}
	leaf := leaves[0]
	path, rest := []*x509.Certificate{leaf}, slices.DeleteFunc(slices.Clone(certs), func(c *x509.Certificate) bool { return c == leaf })
	for current := leaf; !selfSigned(current); {
		i := slices.IndexFunc(rest, func(c *x509.Certificate) bool {
			return bytes.Equal(current.RawIssuer, c.RawSubject) && current.CheckSignatureFrom(c) == nil
		})
		if i < 0 {
			break
		}
		current = rest[i]
		path = append(path, current)
		rest = slices.Delete(rest, i, i+1)
	}
	if len(rest) > 0 {
		return refuse("not_chain", "The text holds a certificate that is not part of this certificate's chain ("+subjectName(rest[0])+"). Remove it, then try again.")
	}
	if selfSigned(leaf) {
		return refuse("self_signed", "This certificate is self-signed, so every visitor's browser would warn about it. Use a certificate from a certificate authority, or go back to a free certificate.")
	}
	switch {
	case now.Before(leaf.NotBefore):
		return refuse("not_yet_valid", "This certificate is valid only from "+day(leaf.NotBefore)+" (UTC). Install it on or after that day.")
	case !now.Before(leaf.NotAfter):
		return refuse("expired", "This certificate expired on "+day(leaf.NotAfter)+" (UTC). Get a new one from your certificate provider.")
	}
	for _, c := range path[1:] {
		if now.Before(c.NotBefore) || !now.Before(c.NotAfter) {
			return refuse("chain_expired", "The authority certificate "+subjectName(c)+" in the chain is not valid now (valid "+day(c.NotBefore)+" to "+day(c.NotAfter)+"). Get its current version from your certificate provider.")
		}
	}
	served, trusted, complete := servedChain(path, roots, now)
	if !complete {
		return refuse("incomplete", "The chain is not complete: "+issuerName(path[len(path)-1])+" issued the last certificate, and its certificate is not in the text or known to this server. Paste the intermediate certificates your certificate provider gave you (often called the CA bundle) after your certificate.")
	}
	if len(served) > maxServed {
		return refuse("too_long", "The chain has more than 4 certificates besides the root, more than this server installs. Paste your certificate and only the intermediates your provider lists for it.")
	}
	if (len(leaf.ExtKeyUsage) > 0 || len(leaf.UnknownExtKeyUsage) > 0) && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
		return refuse("not_for_websites", "This certificate is not made for websites: it does not allow server authentication. Ask your certificate provider for an SSL/TLS certificate.")
	}
	if r := checkNames(leaf, domains, primary); r != nil {
		return Certificate{}, r
	}
	keyPEM, r := readKey(keyText, leaf.PublicKey)
	if r != nil {
		return Certificate{}, r
	}
	var chain bytes.Buffer
	for _, c := range served {
		_ = pem.Encode(&chain, &pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	}
	sum := sha256.Sum256(leaf.Raw)
	return Certificate{
		ChainPEM:    chain.String(),
		KeyPEM:      keyPEM,
		Fingerprint: hex.EncodeToString(sum[:]),
		Names:       slices.Sorted(slices.Values(leaf.DNSNames)),
		Issuer:      issuerName(leaf),
		NotBefore:   leaf.NotBefore.UTC(),
		NotAfter:    leaf.NotAfter.UTC(),
		Trusted:     trusted,
	}, nil
}

// readCertificates reads every CERTIFICATE block of text. Text between
// blocks is passed over, but a block that cannot be read, a block of
// another kind, or more than maxBlocks, make the whole text unreadable.
func readCertificates(text string) ([]*x509.Certificate, bool) {
	data := []byte(text)
	if n := bytes.Count(data, []byte("-----BEGIN ")); n == 0 || n > maxBlocks {
		return nil, false
	}
	var out []*x509.Certificate
	for rest := data; ; {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if b.Type != "CERTIFICATE" || len(b.Headers) != 0 {
			return nil, false
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return nil, false
		}
		out = append(out, c)
	}
	// pem.Decode passes over a malformed block; equal counts show that it
	// passed over none.
	return out, len(out) == bytes.Count(data, []byte("-----BEGIN "))
}

// servedChain answers the certificates to install (path without a root at
// its end), whether this system's trust store (roots) vouches for them,
// and whether the chain is complete: it reaches a root in roots, or ends
// at a root the person included.
func servedChain(path []*x509.Certificate, roots *x509.CertPool, now time.Time) ([]*x509.Certificate, bool, bool) {
	last := path[len(path)-1]
	served := path
	if selfSigned(last) {
		served = path[:len(path)-1]
	}
	intermediates := x509.NewCertPool()
	for _, c := range served[1:] {
		intermediates.AddCert(c)
	}
	verify := func(pool *x509.CertPool) bool {
		chains, err := path[0].Verify(x509.VerifyOptions{Intermediates: intermediates, Roots: pool, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
		return err == nil && len(chains) > 0
	}
	if verify(roots) {
		return served, true, true
	}
	if selfSigned(last) {
		own := x509.NewCertPool()
		own.AddCert(last)
		return served, false, verify(own)
	}
	return served, false, false
}

// checkNames holds the leaf's names to what the account broker installs:
// domains only, no wildcard, the main domain among them, and each one a
// domain of the website.
func checkNames(leaf *x509.Certificate, domains []string, primary string) *Refusal {
	if len(leaf.IPAddresses) != 0 || len(leaf.EmailAddresses) != 0 || len(leaf.URIs) != 0 {
		return &Refusal{Code: "not_a_domain", Why: "The certificate also names an IP address, an email address or a web address. This server installs website certificates that name domains only."}
	}
	for _, name := range leaf.DNSNames {
		if strings.HasPrefix(name, "*.") {
			return &Refusal{Code: "wildcard", Why: "The certificate names " + name + ", a wildcard. This server installs certificates that name each domain, such as " + primary + " and www." + strings.TrimPrefix(primary, "www.") + ". Ask your certificate provider for one like that, or go back to a free certificate."}
		}
	}
	if !slices.Contains(leaf.DNSNames, primary) {
		return &Refusal{Code: "other_domain", Why: "The certificate is for " + leafNames(leaf) + ", not for " + primary + ", this website's main domain. Use the certificate issued for " + primary + "."}
	}
	var extra []string
	for _, name := range leaf.DNSNames {
		if !slices.Contains(domains, name) && !slices.Contains(extra, name) {
			extra = append(extra, name)
		}
	}
	if len(extra) > 0 {
		what, them := extra[0]+" is not a domain", "it"
		if len(extra) > 1 {
			what, them = strings.Join(extra, ", ")+" are not domains", "them"
		}
		return &Refusal{Code: "extra_name", Why: "The certificate also names " + strings.Join(extra, ", ") + ", but " + what + " of this website. Add " + them + " to the website under Domains first, then install the certificate again."}
	}
	if len(slices.Compact(slices.Sorted(slices.Values(leaf.DNSNames)))) != len(leaf.DNSNames) {
		return &Refusal{Code: "form", Why: "The certificate names the same domain twice, which this server does not install. Ask your certificate provider to issue it again."}
	}
	return nil
}

// readKey reads the private key, one PEM block, and answers it as PKCS #8
// PEM when it is of a kind the broker installs (an RSA key of 2048 to 4096
// bits, or an ECDSA P-256 or P-384 key) and belongs to pub.
func readKey(text string, pub crypto.PublicKey) ([]byte, *Refusal) {
	data := []byte(text)
	defer clear(data)
	unreadable := &Refusal{Code: "key_form", Why: "The private key could not be read. Paste it in PEM form, from its -----BEGIN line to its -----END line, unchanged."}
	if bytes.Count(data, []byte("-----BEGIN ")) != 1 {
		return nil, unreadable
	}
	b, _ := pem.Decode(data)
	if b == nil {
		return nil, unreadable
	}
	defer clear(b.Bytes)
	if b.Type == "ENCRYPTED PRIVATE KEY" || b.Headers["Proc-Type"] != "" {
		return nil, &Refusal{Code: "key_encrypted", Why: "The private key is protected with a passphrase. Remove the passphrase on your own computer (openssl pkey -in key.pem -out key-plain.pem), then paste the key again."}
	}
	if len(b.Headers) != 0 {
		return nil, unreadable
	}
	var key any
	var err error
	switch b.Type {
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(b.Bytes)
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(b.Bytes)
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(b.Bytes)
	default:
		return nil, unreadable
	}
	if err != nil {
		return nil, unreadable
	}
	kind := &Refusal{Code: "key_kind", Why: "The private key is not of a kind this server installs: an RSA key of 2048 to 4096 bits, or an ECDSA key on P-256 or P-384."}
	var signer crypto.Signer
	switch k := key.(type) {
	case *rsa.PrivateKey:
		if bits := k.N.BitLen(); bits < 2048 || bits > 4096 {
			return nil, kind
		}
		signer = k
	case *ecdsa.PrivateKey:
		if k.Curve != elliptic.P256() && k.Curve != elliptic.P384() {
			return nil, kind
		}
		signer = k
	default:
		return nil, kind
	}
	if p, ok := signer.Public().(interface{ Equal(crypto.PublicKey) bool }); !ok || !p.Equal(pub) {
		return nil, &Refusal{Code: "key_mismatch", Why: "The private key does not belong to this certificate. Use the key that was made together with the certificate request (CSR) for this certificate."}
	}
	der, err := x509.MarshalPKCS8PrivateKey(signer)
	if err != nil {
		return nil, unreadable
	}
	defer clear(der)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// selfSigned reports a certificate that names itself as its issuer and is
// signed by its own key.
func selfSigned(c *x509.Certificate) bool {
	return bytes.Equal(c.RawIssuer, c.RawSubject) && c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil
}

func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// leafNames are the first five DNS names of a certificate, for a refusal.
func leafNames(c *x509.Certificate) string {
	names, more := c.DNSNames, ""
	if len(names) > 5 {
		names, more = names[:5], " and more"
	}
	if len(names) == 0 {
		return "no domain name"
	}
	return strings.Join(names, ", ") + more
}

// issuerName is the authority's common name, or its organization, as one
// short line of printable text.
func issuerName(c *x509.Certificate) string {
	name := c.Issuer.CommonName
	if name == "" && len(c.Issuer.Organization) > 0 {
		name = c.Issuer.Organization[0]
	}
	if name = printable(name, 100); name == "" {
		return "an unnamed authority"
	}
	return name
}

// subjectName is a certificate's own common name, or its organization.
func subjectName(c *x509.Certificate) string {
	name := c.Subject.CommonName
	if name == "" && len(c.Subject.Organization) > 0 {
		name = c.Subject.Organization[0]
	}
	if name = printable(name, 100); name == "" {
		return fmt.Sprintf("serial %x", c.SerialNumber)
	}
	return name
}

// printable keeps letters, marks, digits, punctuation, symbols and spaces,
// trimmed to limit bytes on a rune boundary.
func printable(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S) || r == ' ' {
			return r
		}
		return -1
	}, s)
	for len(s) > limit {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return strings.TrimSpace(s)
}
