package hostaccounts

import (
	"context"
	"errors"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// The chain a moved Apache site's certificate gets (serverTLSChain): the
// file mod_ssl sent it from, as Apache 2.4.58 with OpenSSL 3.0.13 sent it.
// SSLCertificateChainFile is read whenever it is named, even beside a
// certificate file with its own chain; SSLCACertificateFile only when
// there is no chain file and the certificate file holds the leaf alone.
// The files are made up in /etc/pki, a folder TLSRead reads.

const (
	chainConfFile = "/etc/httpd/conf.d/blog.conf"
	chainCert     = "/etc/pki/tls/certs/blog.crt"
	chainKey      = "/etc/pki/tls/private/blog.key"
	chainFile     = "/etc/pki/tls/certs/blog-chain.crt"
	chainCA       = "/etc/pki/tls/certs/ca-bundle.crt"
)

// chainApache is blog.example.test's Apache virtual host with the
// certificate and key files above and the chain and CA lines given ("" for
// none).
func chainApache(chain, ca string) string {
	v := "<VirtualHost 203.0.113.5:443>\nServerName blog.example.test\nServerAlias www.blog.example.test\nDocumentRoot /var/www/blog\nSSLEngine on\nSSLCertificateFile " + chainCert + "\nSSLCertificateKeyFile " + chainKey + "\n"
	if chain != "" {
		v += "SSLCertificateChainFile " + chain + "\n"
	}
	if ca != "" {
		v += "SSLCACertificateFile " + ca + "\n"
	}
	return v + "</VirtualHost>\n"
}

// chainMove is panelSite serving chainApache(chain, ca), its certificate
// file answering cert, its key file p.key, and each file in files answering
// its text.
func chainMove(t *testing.T, old oldCertificate, chain, ca, cert string, files map[string]string) (*store, *fakeMigrate, Migration, record) {
	t.Helper()
	p := panelPEMOf(t, old)
	return panelSite(t, old, func(f *fakeMigrate) {
		apacheOnly(t, f, chainConfFile, chainApache(chain, ca))
		f.answers[readFile(t, chainCert)] = cert
		f.answers[readFile(t, chainKey)] = p.key
		for file, text := range files {
			f.answers[readFile(t, file)] = text
		}
	})
}

func moveCertificate(s *store, m Migration, r record) (MigrateCertificateResult, error) {
	return s.migrateCertificate(context.Background(), r.Account.ID, MigrateCertificateInput{Migration: m.ID, ExpectedRevision: r.Account.Revision, Reason: "Move a website here"}, "test operator")
}

// unchanged fails when the account moved past r's revision.
func unchanged(t *testing.T, s *store, r record) {
	t.Helper()
	if after := recordFor(t, s, r.Account.ID); after.Account.Revision != r.Account.Revision || after.Account.Certificate != r.Account.Certificate {
		t.Fatalf("the account changed: %+v", after.Account)
	}
}

// TestChainFileGivesTheLeafItsChain: a certificate file with the leaf
// alone and a chain file with the intermediate is copied with that chain.
// The chain file is read once, and the CA file beside it never: once a
// chain file is set mod_ssl builds no chain from the CA file. Text and
// blocks of another kind in the chain file are passed over, as OpenSSL
// passes over them, and a root in it is left out of what is installed.
func TestChainFileGivesTheLeafItsChain(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	root := string(pemOf("CERTIFICATE", old.root.cert.Raw))
	for name, text := range map[string]string{
		"the intermediate":         p.mid,
		"the intermediate, a root": p.mid + root,
		"text and parameters":      "subject=CN = Old Server Intermediate\n" + p.mid + "\n# the root\n" + p.params + root,
	} {
		s, f, m, r := chainMove(t, old, chainFile, chainCA, p.leaf, map[string]string{chainFile: text})
		copyCertificate(t, s, m, r, old)
		if n := count(f.commands, readFile(t, chainFile)); n != 1 {
			t.Fatalf("%s: the chain file was read %d times", name, n)
		}
		if strings.Contains(strings.Join(f.commands, "\n"), chainCA) {
			t.Fatalf("%s: the CA file was read beside a chain file", name)
		}
	}
}

// TestChainFileIsReadBesideTheCertificatesOwnChain: mod_ssl sends the
// chain file even over a chain in the certificate file (it then reads only
// the certificate file's first certificate), so the chain file is read,
// and the certificate step verifies the leaf against both. A certificate
// file whose own chain is not the leaf's still copies with the chain
// file's; the leaf and intermediate with the root as the chain file, as
// the integration run sent them, copy as the leaf and intermediate.
func TestChainFileIsReadBesideTheCertificatesOwnChain(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	other := string(pemOf("CERTIFICATE", newTestIssuer(t, "Unrelated Intermediate", newTestIssuer(t, "Unrelated Root", nil)).cert.Raw))
	root := string(pemOf("CERTIFICATE", old.root.cert.Raw))
	for name, files := range map[string][2]string{
		"another chain in the certificate file": {p.leaf + other, p.mid},
		"the root as the chain file":            {p.leaf + p.mid, root},
	} {
		s, f, m, r := chainMove(t, old, chainFile, "", files[0], map[string]string{chainFile: files[1]})
		copyCertificate(t, s, m, r, old)
		if n := count(f.commands, readFile(t, chainFile)); n != 1 {
			t.Fatalf("%s: the chain file was read %d times", name, n)
		}
	}
	// Without the chain file the unrelated chain verifies nothing.
	s, _, m, r := chainMove(t, old, "", "", p.leaf+other, nil)
	if got, err := moveCertificate(s, m, r); err != nil || got.Copied || got.Refused != "untrusted" {
		t.Fatalf("the unrelated chain alone: %+v %v", got, err)
	}
}

// TestCAFileCountsOnlyForALeafAlone: the CA file is read for a certificate
// file with the leaf alone and no chain file, as OpenSSL then builds the
// chain from it, and not when the certificate file holds a chain, or when
// the chain file names the certificate file, which mod_ssl reads past its
// first certificate.
func TestCAFileCountsOnlyForALeafAlone(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	root := string(pemOf("CERTIFICATE", old.root.cert.Raw))
	s, f, m, r := chainMove(t, old, "", chainCA, p.leaf, map[string]string{chainCA: p.mid + root})
	copyCertificate(t, s, m, r, old)
	if n := count(f.commands, readFile(t, chainCA)); n != 1 {
		t.Fatalf("the CA file was read %d times", n)
	}

	s, f, m, r = chainMove(t, old, "", chainCA, p.leaf+p.mid, nil)
	copyCertificate(t, s, m, r, old)
	if strings.Contains(strings.Join(f.commands, "\n"), chainCA) {
		t.Fatal("the CA file was read beside the certificate file's own chain")
	}

	s, f, m, r = chainMove(t, old, chainCert, chainCA, p.leaf+p.mid, nil)
	copyCertificate(t, s, m, r, old)
	if n := count(f.commands, readFile(t, chainCert)); n != 1 || strings.Contains(strings.Join(f.commands, "\n"), chainCA) {
		t.Fatalf("the certificate file as its chain file: read %d times; commands:\n%s", n, strings.Join(f.commands, "\n"))
	}
}

// TestUnusableChainFileIsRefusedForALeafAlone: a chain or CA file the copy
// needs but cannot use is refused before anything is installed, naming
// the file, the line that names it and what to do: outside the folders
// Sifruno reads, not on the old server, larger than a certificate file
// (a system CA bundle), without a certificate, or with more certificates
// than the certificate step reads. A file outside the
// folders is not read at all.
func TestUnusableChainFileIsRefusedForALeafAlone(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	const outside = "/var/www/blog/chain.pem"
	bundle := strings.Repeat(p.mid, sitesource.MaxTLSFile/len(p.mid)+1)
	const next = "Put the chain after the certificate in the certificate file on the old server, then try again."
	for _, tc := range []struct {
		name, chain, ca, file, text string
		fail                        bool
		want                        string
	}{
		{"a chain file outside the folders", outside, "", outside, "", false, "SSLCertificateChainFile, for the certificate's chain"},
		{"a missing chain file", chainFile, "", chainFile, "", true, "SSLCertificateChainFile, for the certificate's chain"},
		{"a chain file of parameters alone", chainFile, "", chainFile, p.params, false, "SSLCertificateChainFile, for the certificate's chain"},
		{"a system CA bundle", "", chainCA, chainCA, bundle, false, "SSLCACertificateFile, which Apache builds the certificate's chain from"},
		{"a CA file of many authorities", "", chainCA, chainCA, strings.Repeat(p.mid, maxBundleCertificates+1), false, "SSLCACertificateFile, which Apache builds the certificate's chain from"},
		{"a CA file outside the folders", "", outside, outside, "", false, "SSLCACertificateFile, which Apache builds the certificate's chain from"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, m, r := chainMove(t, old, tc.chain, tc.ca, p.leaf, nil)
			if tc.text != "" {
				f.answers[readFile(t, tc.file)] = tc.text
			}
			if tc.fail {
				f.fails[readFile(t, tc.file)] = fakeFailure{out: "/usr/bin/head: cannot open '" + tc.file + "' for reading: No such file or directory", code: 1}
			}
			got, err := moveCertificate(s, m, r)
			if got.Copied {
				t.Fatalf("copied: %+v", got)
			}
			sourceRefusal(t, err, p.key, tc.file, "It is the file the virtual host names in "+tc.want+", and the certificate file holds no chain of its own, so the certificate is not copied.", next)
			unchanged(t, s, r)
			if tc.file == outside && strings.Contains(strings.Join(f.commands, "\n"), outside) {
				t.Fatal("a file outside the folders was read")
			}
		})
	}
	// A file without a certificate, or with too many, says so.
	s, _, m, r := chainMove(t, old, chainFile, "", p.leaf, map[string]string{chainFile: p.params})
	_, err := moveCertificate(s, m, r)
	sourceRefusal(t, err, p.key, "The file "+chainFile+" holds no certificate (no CERTIFICATE block).")
	s, _, m, r = chainMove(t, old, "", chainCA, p.leaf, map[string]string{chainCA: strings.Repeat(p.mid, 17)})
	_, err = moveCertificate(s, m, r)
	sourceRefusal(t, err, p.key, "The file "+chainCA+" holds 17 certificates, more than the 16 of a certificate's chain Sifruno reads: it is a bundle of many authorities.")
}

// TestUnusableChainFileBesideTheCertificatesOwnChain: when the certificate
// file holds a chain of its own, a chain file the copy cannot use leaves
// that chain to the certificate step, which installs it because it
// verifies. An old server that stops answering is not taken for a missing
// file.
func TestUnusableChainFileBesideTheCertificatesOwnChain(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	const outside = "/root/blog-chain.pem"
	for _, tc := range []struct {
		name, chain, text string
		fail              bool
	}{
		{"outside the folders", outside, "", false},
		{"missing", chainFile, "", true},
		{"too large", chainFile, strings.Repeat(p.mid, sitesource.MaxTLSFile/len(p.mid)+1), false},
		{"no certificate", chainFile, p.params, false},
		{"too many certificates", chainFile, strings.Repeat(p.mid, maxBundleCertificates+1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, m, r := chainMove(t, old, tc.chain, "", p.leaf+p.mid, nil)
			if tc.text != "" {
				f.answers[readFile(t, tc.chain)] = tc.text
			}
			if tc.fail {
				f.fails[readFile(t, tc.chain)] = fakeFailure{out: "/usr/bin/head: cannot open '" + tc.chain + "' for reading: No such file or directory", code: 1}
			}
			copyCertificate(t, s, m, r, old)
		})
	}
	s, f, m, r := chainMove(t, old, chainFile, "", p.leaf+p.mid, nil)
	f.fails[readFile(t, chainFile)] = fakeFailure{out: "ssh: connect to host source.example.test port 22: Connection timed out", code: 255}
	got, err := moveCertificate(s, m, r)
	var failed *MigrationError
	if got.Copied || !errors.As(err, &failed) || failed.Step == "source" {
		t.Fatalf("a failed connection: %+v %v", got, err)
	}
	unchanged(t, s, r)
}

// TestDirectAdminCacertIsNotGuessed: DirectAdmin's .cacert is read because
// its Apache names it in SSLCACertificateFile, never because it sits
// beside the .cert: a virtual host without that line reads no .cacert,
// and nginx's .cert.combined, which holds the chain, needs none.
func TestDirectAdminCacertIsNotGuessed(t *testing.T) {
	const daConf = "/usr/local/directadmin/data/users/fred/httpd.conf"
	const base = "/usr/local/directadmin/data/users/fred/domains/blog.example.test"
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	s, f, m, r := panelSite(t, old, func(f *fakeMigrate) {
		apacheOnly(t, f, daConf, "<VirtualHost 203.0.113.20:443 >\n\tSSLEngine on\n\tSSLCertificateFile "+base+".cert\n\tSSLCertificateKeyFile "+base+".key\n\tServerName blog.example.test\n\tServerAlias www.blog.example.test\n\tDocumentRoot /var/www/blog\n</VirtualHost>\n")
		f.answers[readFile(t, base+".cert")] = p.leaf
		f.answers[readFile(t, base+".key")] = p.key
		f.answers[readFile(t, base+".cacert")] = p.mid
	})
	if got, err := moveCertificate(s, m, r); err != nil || got.Copied || got.Refused != "untrusted" {
		t.Fatalf("no chain named: %+v %v", got, err)
	}
	if count(f.commands, readFile(t, base+".cacert")) != 0 {
		t.Fatal("the .cacert was read though no line names it")
	}

	s, f, m, r = panelSite(t, old, func(f *fakeMigrate) {
		f.answers[sitesource.NginxDumpCommand] = nginxTLS(t, base+".cert.combined", base+".key")
		f.answers[readFile(t, base+".cert.combined")] = p.leaf + p.mid
		f.answers[readFile(t, base+".key")] = p.key
	})
	copyCertificate(t, s, m, r, old)
	if count(f.commands, readFile(t, base+".cacert")) != 0 {
		t.Fatal("the .cacert was read beside nginx's .cert.combined")
	}
}

// TestHestiaCPApacheChainComesFromItsOwnCopy: HestiaCP's Apache-only site
// names its .crt, .key and .ca below the home; the .ca, the chain, is read
// from HestiaCP's own copy once its way is checked, as the others are, and
// a way root alone does not hold is refused before root reads it.
func TestHestiaCPApacheChainComesFromItsOwnCopy(t *testing.T) {
	const conf = "/etc/apache2/conf.d/domains/blog.example.test.ssl.conf"
	const home = "/home/admin/conf/web/blog.example.test/ssl/blog.example.test"
	const data = "/usr/local/hestia/data/users/admin/ssl/blog.example.test"
	way := func(t *testing.T, ext string) string {
		t.Helper()
		command, err := sitesource.TLSPathCommand(home + ext)
		if err != nil {
			t.Fatal(err)
		}
		return command
	}
	vhost := "<VirtualHost 203.0.113.10:443>\n    ServerName blog.example.test\n    ServerAlias www.blog.example.test\n    DocumentRoot /var/www/blog\n    SSLEngine on\n    SSLVerifyClient none\n    SSLCertificateFile " + home + ".crt\n    SSLCertificateKeyFile " + home + ".key\n    SSLCertificateChainFile " + home + ".ca\n</VirtualHost>\n"
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	site := func(bad map[string]string) func(f *fakeMigrate) {
		return func(f *fakeMigrate) {
			apacheOnly(t, f, conf, vhost)
			for ext, text := range map[string]string{".crt": p.leaf, ".key": p.key, ".ca": p.mid} {
				lines := map[string]string{}
				if ext == ".ca" {
					lines = bad
				}
				f.answers[way(t, ext)] = hestiaWay(data+ext, lines)
				f.answers[readFile(t, home+ext)] = text
			}
		}
	}
	s, f, m, r := panelSite(t, old, site(nil))
	copyCertificate(t, s, m, r, old)
	if count(f.commands, way(t, ".ca")) != 1 || count(f.commands, readFile(t, home+".ca")) != 1 || !strings.HasSuffix(readFile(t, home+".ca"), " -- "+data+".ca") {
		t.Fatalf("the chain was not read once from HestiaCP's copy:\n%s", strings.Join(f.commands, "\n"))
	}
	if strings.Contains(strings.Join(f.commands, "\n"), "/home/admin/conf") {
		t.Fatal("a command named the home")
	}

	s, f, m, r = panelSite(t, old, site(map[string]string{data + ".ca": "symbolic link|root|0|0|777"}))
	_, err := moveCertificate(s, m, r)
	sourceRefusal(t, err, p.key, data+".ca", "It is the file the virtual host names in SSLCertificateChainFile")
	if count(f.commands, readFile(t, home+".ca")) != 0 {
		t.Fatal("root read the chain after its way was refused")
	}
	unchanged(t, s, r)
}
