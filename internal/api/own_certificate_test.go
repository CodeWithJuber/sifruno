package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/owncert"
)

// certBroker is domainsBroker with the certificate operation: it installs
// what it is given as the broker does, at the account's revision, and
// keeps the key it was sent so a test can see it arrived and was not kept
// elsewhere.
type certBroker struct {
	*domainsBroker
	certMu sync.Mutex
	certs  []string
	keys   []string
	// certErr, when set, is the answer, and nothing is installed.
	certErr error
}

func (b *certBroker) SetCertificate(_ context.Context, id string, in hostaccounts.CertificateInput, actor string) (hostaccounts.CertificateResult, error) {
	b.certMu.Lock()
	b.certs = append(b.certs, in.CertPEM)
	b.keys = append(b.keys, in.KeyPEM)
	err := b.certErr
	b.certMu.Unlock()
	if err != nil {
		return hostaccounts.CertificateResult{}, err
	}
	block, _ := pem.Decode([]byte(in.CertPEM))
	leaf, perr := x509.ParseCertificate(block.Bytes)
	if perr != nil {
		return hostaccounts.CertificateResult{}, hostaccounts.ErrInvalid
	}
	sum := sha256.Sum256(leaf.Raw)
	state := hostaccounts.CertificateState{NotAfter: leaf.NotAfter.Unix(), Fingerprint: hex.EncodeToString(sum[:]), Names: strings.Join(slices.Sorted(slices.Values(leaf.DNSNames)), ",")}
	call := fmt.Sprintf("certificate %s rev=%d reason=%q actor=%s", id, in.ExpectedRevision, in.Reason, actor)
	a, err := b.changed(call, id, in.ExpectedRevision, func(a *hostaccounts.Account) { a.Certificate = state })
	if err != nil {
		return hostaccounts.CertificateResult{}, err
	}
	return hostaccounts.CertificateResult{Account: a, Certificate: state}, nil
}

// testAuthority is a person's own certificate authority, made for a test.
type testAuthority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func newTestAuthority(t *testing.T) testAuthority {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Bakery Test CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return testAuthority{cert: cert, key: key, pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

// issue answers a certificate for names, its key in PEM, and its
// fingerprint.
func (ca testAuthority) issue(t *testing.T, names ...string) (certPEM, keyPEM, fingerprint string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, key.Public(), ca.key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	sum := sha256.Sum256(der)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})), hex.EncodeToString(sum[:])
}

type ownFixture struct {
	siteFixture
	broker *certBroker
	certs  *certificatesFake
	store  *owncert.Store
	site   Website
	other  Website
}

// newOwnFixture is a panel with two websites, example.com and
// other.example, a certificate manager and the record of own
// certificates.
func newOwnFixture(t *testing.T) ownFixture {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	other := makeSite(t, runner, "other.example", "8.3")
	b := &certBroker{domainsBroker: &domainsBroker{sitesBroker: broker}}
	certs := &certificatesFake{waiting: map[string][]string{}, done: make(chan struct{}, 10)}
	store, err := owncert.Open(filepath.Join(realTempDir(t), "own-certificates"))
	if err != nil {
		t.Fatal(err)
	}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, Certificates: certs, OwnCertificates: store, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	broker.mu.Lock()
	broker.changes = nil
	otherAccount := broker.accounts[1]
	broker.mu.Unlock()
	return ownFixture{siteFixture: f, broker: b, certs: certs, store: store, site: site, other: website(otherAccount, other, nil)}
}

func (o ownFixture) install(cookie *http.Cookie, csrf string, site Website, chain, key string) *httptest.ResponseRecorder {
	return websiteRequest(o.handler, "POST", sitePath(site, ownCertificateAction), map[string]any{"certificate": chain, "private_key": key, "expected_revision": site.Revision}, cookie, csrf)
}

// An admin installs a website's own certificate. The Panel helper gets the
// website's certificate and the key; the answer, the website's read and
// the list say it is the website's own, and none of them holds the key.
func TestOwnCertificateInstall(t *testing.T) {
	o := newOwnFixture(t)
	cookie, csrf := websiteSignIn(t, o.siteFixture)
	ca := newTestAuthority(t)
	leaf, key, fingerprint := ca.issue(t, "example.com")
	// The authority's certificate is in the paste, as a person's own
	// authority gives it; it is not served.
	w := o.install(cookie, csrf, o.site, ca.pem+"\n"+leaf, key)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	keyBody := strings.Split(key, "\n")[1]
	if strings.Contains(w.Body.String(), "PRIVATE KEY") || strings.Contains(w.Body.String(), keyBody) {
		t.Fatalf("the key is in the answer: %s", w.Body.String())
	}
	got := decodeDetail(t, w)
	own := got.HTTPS.Own
	if !got.HTTPS.On || got.HTTPS.Source != "own" || own == nil || !slices.Equal(own.Names, []string{"example.com"}) || own.Issuer != "Bakery Test CA" || own.Trusted || own.FreeAsked || len(own.NotNamed) != 0 || got.Revision != o.site.Revision+1 {
		t.Fatalf("answer %+v own %+v", got.HTTPS, own)
	}
	if len(o.broker.certs) != 1 || o.broker.certs[0] != leaf || !strings.HasPrefix(o.broker.keys[0], "-----BEGIN PRIVATE KEY-----") {
		t.Fatalf("sent %q", o.broker.certs)
	}
	want := fmt.Sprintf(`certificate %s rev=%d reason="Own certificate installed on the website's page" actor=local-operator`, o.site.AccountID, o.site.Revision)
	if !slices.Equal(o.broker.changes, []string{want}) {
		t.Fatalf("broker changes %q", o.broker.changes)
	}
	if r, ok, err := o.store.Installed(o.site.AccountID, fingerprint); err != nil || !ok || r.Issuer != "Bakery Test CA" || r.By != "local-operator" {
		t.Fatalf("record %+v %v %v", r, ok, err)
	}
	read := websiteRequest(o.handler, "GET", "/api/v1/websites/sites/"+o.site.AccountID, nil, cookie, "")
	if d := decodeDetail(t, read); d.HTTPS.Source != "own" || d.HTTPS.Own == nil {
		t.Fatalf("read %s", read.Body.String())
	}
	list := websiteRequest(o.handler, "GET", "/api/v1/websites/sites", nil, cookie, "")
	sites := decodeSites(t, list.Body.Bytes())
	marked := 0
	for _, s := range sites {
		if s.HTTPS.Source == "own" {
			marked++
			if s.AccountID != o.site.AccountID {
				t.Fatalf("another website is marked: %+v", s)
			}
		}
	}
	if marked != 1 {
		t.Fatalf("list %s", list.Body.String())
	}
	// Nothing asked the certificate manager to replace it.
	select {
	case <-o.certs.done:
		t.Fatalf("a refresh after the install: %+v", o.certs.refreshed)
	default:
	}
}

// The website's customer installs it too; a customer of another website
// gets the answer a missing website gets, and nothing reaches the broker.
func TestOwnCertificateCustomer(t *testing.T) {
	o := newOwnFixture(t)
	cookie, csrf := websiteSignIn(t, o.siteFixture)
	ca := newTestAuthority(t)
	leaf, key, _ := ca.issue(t, "example.com")
	theirs, theirsCSRF := customerSession(t, o.siteFixture, cookie, csrf, "florist", loopback(o.siteFixture), o.other.AccountID)
	w := o.install(theirs, theirsCSRF, o.site, ca.pem+leaf, key)
	missing := o.install(theirs, theirsCSRF, Website{AccountID: strings.Repeat("f", 32), Revision: 1}, ca.pem+leaf, key)
	if w.Code != 404 || problem(w) != "website_not_found" || w.Body.String() != missing.Body.String() || len(o.broker.certs) != 0 {
		t.Fatalf("another's website: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(o.handler, "POST", sitePath(o.site, freeCertificateAction), map[string]any{"expected_revision": o.site.Revision}, theirs, theirsCSRF); w.Code != 404 {
		t.Fatalf("free on another's website: %d %s", w.Code, w.Body.String())
	}
	mine, mineCSRF := customerSession(t, o.siteFixture, cookie, csrf, "bakery", loopback(o.siteFixture), o.site.AccountID)
	w = o.install(mine, mineCSRF, o.site, ca.pem+leaf, key)
	if w.Code != 200 || decodeDetail(t, w).HTTPS.Source != "own" || strings.Contains(w.Body.String(), "PRIVATE KEY") {
		t.Fatalf("own website: %d %s", w.Code, w.Body.String())
	}
	if !strings.HasSuffix(o.broker.changes[0], "actor=customer:bakery") {
		t.Fatalf("broker changes %q", o.broker.changes)
	}
}

// A refusal says what is wrong in plain words, before the broker is asked;
// a refusal of the broker's own is named too; neither holds the key, and
// neither leaves a record behind.
func TestOwnCertificateRefusals(t *testing.T) {
	o := newOwnFixture(t)
	cookie, csrf := websiteSignIn(t, o.siteFixture)
	ca := newTestAuthority(t)
	leaf, key, fingerprint := ca.issue(t, "example.com")
	otherLeaf, otherKey, _ := ca.issue(t, "other.example")
	_, strangerKey, _ := ca.issue(t, "example.com")
	keyBody := strings.Split(key, "\n")[1]
	for name, c := range map[string]struct {
		chain, key, why string
	}{
		"key of another certificate": {ca.pem + leaf, strangerKey, "The private key does not belong to this certificate"},
		"another domain":             {ca.pem + otherLeaf, otherKey, "not for example.com"},
		"intermediate missing":       {leaf, key, "The chain is not complete"},
		"swapped":                    {key, leaf, "The certificate box holds a private key"},
		"nothing":                    {"", key, "Paste the certificate"},
	} {
		t.Run(name, func(t *testing.T) {
			w := o.install(cookie, csrf, o.site, c.chain, c.key)
			if w.Code != 422 || !strings.Contains(problemDetail(t, w), c.why) || strings.Contains(w.Body.String(), keyBody) || strings.Contains(w.Body.String(), "PRIVATE KEY") {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		})
	}
	if len(o.broker.certs) != 0 {
		t.Fatalf("the broker was asked: %d", len(o.broker.certs))
	}
	if all, _ := o.store.All(); len(all) != 0 {
		t.Fatalf("records %+v", all)
	}

	for _, c := range []struct {
		err  error
		code int
		why  string
	}{
		{fmt.Errorf("%w: leaf does not name example.com", hostaccounts.ErrCertificateRejected), 422, ownCertificateNoMatch},
		{fmt.Errorf("%w: key", hostaccounts.ErrInvalid), 422, ownCertificateForm},
		{hostaccounts.ErrConflict, 409, ""},
	} {
		o.broker.certErr = c.err
		w := o.install(cookie, csrf, o.site, ca.pem+leaf, key)
		if w.Code != c.code || (c.why != "" && problemDetail(t, w) != c.why) || strings.Contains(w.Body.String(), keyBody) {
			t.Fatalf("%v: %d %s", c.err, w.Code, w.Body.String())
		}
		if _, ok, _ := o.store.Installed(o.site.AccountID, fingerprint); ok {
			t.Fatalf("%v: a record of a certificate the broker refused", c.err)
		}
	}

	// A stale page and a suspended website are refused before anything.
	o.broker.certErr = nil
	stale := o.site
	stale.Revision--
	if w := o.install(cookie, csrf, stale, ca.pem+leaf, key); w.Code != 409 || problemDetail(t, w) != websiteStale {
		t.Fatalf("stale: %d %s", w.Code, w.Body.String())
	}
	// A body past the limit is refused with its size in words.
	big := strings.Repeat("a", maxOwnCertificateBody)
	if w := o.install(cookie, csrf, o.site, big, key); w.Code != 413 || !strings.Contains(w.Body.String(), "160 KB") {
		t.Fatalf("too large: %d %s", w.Code, w.Body.String())
	}
}

// Going back to a free certificate asks the certificate manager for one at
// once; the own certificate stays in force until it is installed. A domain
// added to a website with its own certificate is served over http, and the
// page says why.
func TestOwnCertificateFreeAndAddedDomains(t *testing.T) {
	o := newOwnFixture(t)
	cookie, csrf := websiteSignIn(t, o.siteFixture)
	free := func(site Website) *httptest.ResponseRecorder {
		return websiteRequest(o.handler, "POST", sitePath(site, freeCertificateAction), map[string]any{"expected_revision": site.Revision}, cookie, csrf)
	}
	if w := free(o.site); w.Code != 409 || problemDetail(t, w) != freeNotOwn {
		t.Fatalf("without an own certificate: %d %s", w.Code, w.Body.String())
	}
	ca := newTestAuthority(t)
	leaf, key, fingerprint := ca.issue(t, "example.com")
	site := decodeDetail(t, o.install(cookie, csrf, o.site, ca.pem+leaf, key)).Website

	added := decodeDetail(t, websiteRequest(o.handler, "POST", sitePath(site, "domain-add"), map[string]any{"domain": "www.example.com", "expected_revision": site.Revision}, cookie, csrf))
	if len(added.Aliases) != 1 || added.Aliases[0].HTTPS != "not_in_certificate" || added.HTTPS.Own == nil || !slices.Equal(added.HTTPS.Own.NotNamed, []string{"www.example.com"}) {
		t.Fatalf("after adding a domain %+v %+v", added.Aliases, added.HTTPS.Own)
	}
	if s := o.certs.last(t); !s.Own || s.Replace {
		t.Fatalf("refresh after the domain change %+v", s)
	}

	w := free(added.Website)
	got := decodeDetail(t, w)
	if w.Code != 200 || got.HTTPS.Source != "own" || !got.HTTPS.Own.FreeAsked || got.Aliases[0].HTTPS != "pending" {
		t.Fatalf("free: %d %s", w.Code, w.Body.String())
	}
	if s := o.certs.last(t); s.Own || !s.Replace || s.AccountID != site.AccountID || !slices.Equal(s.Aliases, []string{"www.example.com"}) {
		t.Fatalf("refresh after going back to free %+v", s)
	}
	if r, _, _ := o.store.Installed(site.AccountID, fingerprint); r.FreeAskedAt.IsZero() {
		t.Fatalf("record %+v", r)
	}
}

// Without the record of own certificates the routes say so, and change
// nothing.
func TestOwnCertificateNeedsTheRecord(t *testing.T) {
	f, runner, broker, _, site := actionsFixture(t)
	b := &certBroker{domainsBroker: &domainsBroker{sitesBroker: broker}}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	cookie, csrf := websiteSignIn(t, f)
	ca := newTestAuthority(t)
	leaf, key, _ := ca.issue(t, "example.com")
	w := websiteRequest(f.handler, "POST", sitePath(site, ownCertificateAction), map[string]any{"certificate": ca.pem + leaf, "private_key": key, "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 503 || problemDetail(t, w) != ownCertificateNotSetUp || len(b.certs) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
