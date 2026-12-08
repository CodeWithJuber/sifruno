package hostaccounts

import (
	"context"
	"crypto/elliptic"
	"encoding/asn1"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"sifruno/internal/cpsource"
	"sifruno/internal/sitesource"
)

// The certificates below are made when the test runs: a root, an
// intermediate under it ("Old Server Intermediate") and a leaf for
// blog.example.test, as newOldCertificate makes them. The file names are
// made up in the forms the panels give them (sitesource's pleskTLSDirs,
// daTLSFile and hestiaTLSFile cite where those forms come from).

var blogNames = []string{"blog.example.test", "www.blog.example.test"}

// panelPEM is old's leaf, intermediate and key as PEM text, and EC
// parameters as Apache's certificate file may hold them.
type panelPEM struct{ leaf, mid, key, params string }

func panelPEMOf(t *testing.T, old oldCertificate) panelPEM {
	t.Helper()
	// The named curve P-256 (RFC 5480, 2.1.1.1), as openssl ecparam
	// -name prime256v1 prints it.
	oid, err := asn1.Marshal(asn1.ObjectIdentifier{1, 2, 840, 10045, 3, 1, 7})
	if err != nil {
		t.Fatal(err)
	}
	return panelPEM{leaf: old.ssl.Certificate, mid: string(pemOf("CERTIFICATE", old.mid.cert.Raw)), key: old.ssl.Key, params: string(pemOf("EC PARAMETERS", oid))}
}

// keyBody is a line of the key's base64 text: an answer or error that holds
// it holds the key.
func keyBody(key string) string { return strings.Split(strings.TrimSpace(key), "\n")[1] }

// sourceRefusal is err as the certificate step's source error, whose
// detail must name what was refused and never carry the key.
func sourceRefusal(t *testing.T, err error, key string, want ...string) {
	t.Helper()
	var failed *MigrationError
	if !errors.As(err, &failed) || failed.Step != "source" {
		t.Fatalf("not a source error: %v", err)
	}
	for _, w := range want {
		if !strings.Contains(failed.Detail, w) {
			t.Errorf("detail %q lacks %q", failed.Detail, w)
		}
	}
	all := failed.Detail + failed.Output
	if strings.Contains(all, "PRIVATE") || strings.Contains(all, keyBody(key)) {
		t.Fatalf("the refusal carries the key: %q", all)
	}
}

// TestCombinedCertificateFileIsPartedAsTheWebServerReadsIt: a file that
// holds the key, the certificate and its chain together, in any order, as
// Plesk's does, gives the certificate step the certificates alone, leaf
// first, and the key alone, which it then accepts. EC parameters Apache
// reads from the same file are left out. Separate files part the same way.
func TestCombinedCertificateFileIsPartedAsTheWebServerReadsIt(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	const file = "/usr/local/psa/var/certificates/cert-Fx12Ab"
	for name, text := range map[string]string{
		"key first":          p.key + p.leaf + p.mid,
		"key last":           p.leaf + p.mid + p.key,
		"key between":        p.leaf + p.key + p.mid,
		"blank lines":        p.key + "\n" + p.leaf + "\n\n" + p.mid + "\n",
		"parameters at last": p.leaf + p.mid + p.key + p.params,
		"parameters first":   p.params + p.key + p.leaf + p.mid,
	} {
		ssl, err := serverTLS(file, []byte(text), file, []byte(text))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if ssl.Certificate != p.leaf+p.mid || ssl.Key != p.key || ssl.CABundle != "" {
			t.Fatalf("%s: parted as %q / key %t", name, ssl.Certificate, ssl.Key == p.key)
		}
		if _, refusal := copiedCertificate(ssl, "blog.example.test", old.roots, time.Now()); refusal != nil {
			t.Fatalf("%s: refused %+v", name, refusal)
		}
	}
	// A SEC 1 key ("EC PRIVATE KEY") is a key too.
	key := newTestKey(t, elliptic.P256())
	ec := newOldCertificate(t, leafSpec{dns: blogNames, key: key})
	sec1 := string(sec1PEM(t, key))
	ssl, err := serverTLS(file, []byte(sec1+ec.ssl.Certificate), file, []byte(sec1+ec.ssl.Certificate))
	if err != nil || ssl.Certificate != ec.ssl.Certificate || ssl.Key != sec1 {
		t.Fatalf("SEC 1: %v %q", err, ssl.Certificate)
	}
	if _, refusal := copiedCertificate(cpsource.VhostSSL{Certificate: ssl.Certificate, Key: ssl.Key, CABundle: ec.ssl.CABundle}, "blog.example.test", ec.roots, time.Now()); refusal != nil {
		t.Fatalf("SEC 1: refused %+v", refusal)
	}
	// DirectAdmin's files: the certificate and chain in one, the key in
	// another. A certificate in the key file, or parameters in either, are
	// passed over.
	const certFile, keyFile = "/usr/local/directadmin/data/users/fred/domains/blog.example.test.cert.combined", "/usr/local/directadmin/data/users/fred/domains/blog.example.test.key"
	ssl, err = serverTLS(certFile, []byte(p.leaf+p.mid+p.params), keyFile, []byte(p.leaf+p.params+p.key))
	if err != nil || ssl.Certificate != p.leaf+p.mid || ssl.Key != p.key {
		t.Fatalf("separate files: %v %q", err, ssl.Certificate)
	}
	// Text that is not PEM blocks alone is handed on as it is, and the
	// certificate step refuses it as it refuses any.
	ssl, err = serverTLS(certFile, []byte("not a certificate\n"), keyFile, []byte(p.key))
	if err != nil || ssl.Certificate != "not a certificate\n" {
		t.Fatalf("not PEM: %v %q", err, ssl.Certificate)
	}
	if _, refusal := copiedCertificate(ssl, "blog.example.test", old.roots, time.Now()); refusal == nil || refusal.Code != "unusable" {
		t.Fatalf("not PEM was not refused: %+v", refusal)
	}
	ssl, err = serverTLS(certFile, []byte(p.leaf+p.mid), keyFile, []byte(p.key+"trailing text\n"))
	if err != nil || ssl.Key != p.key+"trailing text\n" {
		t.Fatalf("a key file with text after the key: %v", err)
	}
	if _, refusal := copiedCertificate(ssl, "blog.example.test", old.roots, time.Now()); refusal == nil || refusal.Code != "unusable" {
		t.Fatalf("a key file with text after the key was not refused: %+v", refusal)
	}
}

// TestCombinedCertificateFileWithoutOneKeyIsRefused: a file with two keys,
// one with none, and a certificate file without a certificate are refused
// with a reason that names the file and says what to do, never the key.
func TestCombinedCertificateFileWithoutOneKeyIsRefused(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	other := string(pkcs8PEM(t, newTestKey(t, elliptic.P256())))
	const file = "/opt/psa/var/certificates/scfQ7r2Lm"
	_, err := serverTLS(file, []byte(p.key+p.leaf+p.mid+other), file, []byte(p.key+p.leaf+p.mid+other))
	sourceRefusal(t, err, p.key, "The certificate file "+file+", which is also its key file, holds 2 private keys", "cannot tell which one", "Keep only the certificate's key in it on the old server, then try again.")
	if strings.Contains(err.Error(), keyBody(other)) {
		t.Fatal("the refusal carries the other key")
	}
	_, err = serverTLS(file, []byte(p.leaf+p.mid), file, []byte(p.leaf+p.mid))
	sourceRefusal(t, err, p.key, "The certificate file "+file+", which is also its key file, holds no private key, so the certificate is not copied.")
	_, err = serverTLS(file, []byte(p.key+p.params), file, []byte(p.key+p.params))
	sourceRefusal(t, err, p.key, "The certificate file "+file+" holds no certificate (no CERTIFICATE block), so it is not copied.")
	const certFile, keyFile = "/usr/local/directadmin/data/users/fred/domains/blog.example.test.cert", "/usr/local/directadmin/data/users/fred/domains/blog.example.test.key"
	_, err = serverTLS(certFile, []byte(p.leaf), keyFile, []byte(p.key+other))
	sourceRefusal(t, err, p.key, "The key file "+keyFile+" holds 2 private keys")
	_, err = serverTLS(certFile, []byte(p.leaf), keyFile, []byte(p.leaf))
	sourceRefusal(t, err, p.key, "The key file "+keyFile+" holds no private key")
}

// panelSite is serverMigrate with blog.example.test live on this server,
// copied certificates trusted from old's root, and the old server's web
// server configuration set by configure.
func panelSite(t *testing.T, old oldCertificate, configure func(f *fakeMigrate)) (*store, *fakeMigrate, Migration, record) {
	t.Helper()
	s, f, m := serverMigrate(t)
	s.web = &WebOptions{ServerUser: "nobody"}
	s.certRoots = old.roots
	a := createFixtureNamed(t, s, "blog", "blog.example.test")
	if _, err := s.setWeb(context.Background(), a.ID, WebInput{PHPVersion: "8.3", QuotaMiB: 200, ExpectedRevision: a.Revision, Reason: "Go live"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if f.fails == nil {
		f.fails = map[string]fakeFailure{}
	}
	configure(f)
	return s, f, m, recordFor(t, s, a.ID)
}

// apacheOnly answers httpd -S and the one file it names with vhost, and
// nginx -T with no server.
func apacheOnly(t *testing.T, f *fakeMigrate, file, vhost string) {
	t.Helper()
	command, err := sitesource.ConfigFileCommand(file)
	if err != nil {
		t.Fatal(err)
	}
	f.answers[sitesource.NginxDumpCommand] = ""
	f.answers[sitesource.ApacheVhostsCommand] = "*:443                  blog.example.test (" + file + ":1)\n         port 443 namevhost blog.example.test (" + file + ":1)\n"
	f.answers[command] = vhost
}

// nginxTLS is serverDump with the blog served over https from the
// certificate and key files given.
func nginxTLS(t *testing.T, cert, key string) string {
	t.Helper()
	const plain = "    listen 80;\n    server_name blog.example.test www.blog.example.test;\n"
	if strings.Count(serverDump, plain) != 1 {
		t.Fatal("serverDump changed")
	}
	return strings.Replace(serverDump, plain, "    listen 443 ssl;\n    server_name blog.example.test www.blog.example.test;\n    ssl_certificate "+cert+";\n    ssl_certificate_key "+key+";\n", 1)
}

// readFile is the command that reads file as root, or the copy TLSRead
// names for it.
func readFile(t *testing.T, file string) string {
	t.Helper()
	command, err := sitesource.TLSFileCommand(file)
	if err != nil {
		t.Fatal(err)
	}
	return command
}

func count(list []string, s string) int {
	n := 0
	for _, x := range list {
		if x == s {
			n++
		}
	}
	return n
}

// copyCertificate runs the certificate step of the move for r and checks
// the old site's certificate is in.
func copyCertificate(t *testing.T, s *store, m Migration, r record, old oldCertificate) MigrateCertificateResult {
	t.Helper()
	got, err := s.migrateCertificate(context.Background(), r.Account.ID, MigrateCertificateInput{Migration: m.ID, ExpectedRevision: r.Account.Revision, Reason: "Move a website here"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	want := CertificateState{NotAfter: old.leaf.NotAfter.Unix(), Fingerprint: fingerprintOf(old.leaf), Names: strings.Join(blogNames, ",")}
	if !got.Copied || got.Certificate != want || got.Issuer != "Old Server Intermediate" || got.Refused != "" || got.Revision != r.Account.Revision+1 {
		t.Fatalf("result %+v", got)
	}
	answer, _ := json.Marshal(got)
	if strings.Contains(string(answer), "PRIVATE") || strings.Contains(string(answer), keyBody(old.ssl.Key)) {
		t.Fatalf("the answer carries the key: %s", answer)
	}
	return got
}

// TestMoveCopiesPleskCertificate: a Plesk site's certificate file in
// var/certificates holds the key, the certificate and the chain. Apache
// names it in SSLCertificateFile alone and nginx in both of its lines;
// either way it is read once, as root, parted, and the certificate is in
// on this server. The client CA file Apache names is not read.
func TestMoveCopiesPleskCertificate(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	const pleskVhost = "/etc/httpd/conf/plesk.conf.d/vhosts/blog.example.test.conf"
	const certFile = "/usr/local/psa/var/certificates/cert-Fx12Ab"
	const caFile = "/usr/local/psa/var/certificates/cert-Ca34Cd"
	s, f, m, r := panelSite(t, old, func(f *fakeMigrate) {
		apacheOnly(t, f, pleskVhost, "<VirtualHost 203.0.113.5:443 >\n\tServerName \"blog.example.test\"\n\tServerAlias \"www.blog.example.test\"\n\tDocumentRoot \"/var/www/blog\"\n\tSSLEngine on\n\tSSLVerifyClient none\n\tSSLCertificateFile "+certFile+"\n\tSSLCACertificateFile "+caFile+"\n</VirtualHost>\n")
		f.answers[readFile(t, certFile)] = p.key + p.leaf + p.mid
	})
	copyCertificate(t, s, m, r, old)
	if n := count(f.commands, readFile(t, certFile)); n != 1 {
		t.Fatalf("the certificate file was read %d times", n)
	}
	if strings.Contains(strings.Join(f.commands, "\n"), caFile) {
		t.Fatal("the client CA file was read")
	}

	// nginx in front, as Plesk writes it for a site with no CA file.
	old = newOldCertificate(t, leafSpec{dns: blogNames})
	p = panelPEMOf(t, old)
	const scf = "/opt/psa/var/certificates/scfQ7r2Lm"
	s, f, m, r = panelSite(t, old, func(f *fakeMigrate) {
		f.answers[sitesource.NginxDumpCommand] = nginxTLS(t, scf, scf)
		f.answers[readFile(t, scf)] = p.leaf + p.mid + p.key
	})
	copyCertificate(t, s, m, r, old)
	if n := count(f.commands, readFile(t, scf)); n != 1 {
		t.Fatalf("the certificate file was read %d times", n)
	}

	// The same file with a second key is refused before anything is
	// installed, naming the file.
	other := string(pkcs8PEM(t, newTestKey(t, elliptic.P256())))
	s, _, m, r = panelSite(t, old, func(f *fakeMigrate) {
		f.answers[sitesource.NginxDumpCommand] = nginxTLS(t, scf, scf)
		f.answers[readFile(t, scf)] = p.leaf + p.mid + p.key + other
	})
	_, err := s.migrateCertificate(context.Background(), r.Account.ID, MigrateCertificateInput{Migration: m.ID, ExpectedRevision: r.Account.Revision, Reason: "Move a website here"}, "test operator")
	sourceRefusal(t, err, p.key, scf+", which is also its key file, holds 2 private keys")
	if after := recordFor(t, s, r.Account.ID); after.Account.Revision != r.Account.Revision || after.Account.Certificate != r.Account.Certificate {
		t.Fatalf("the account changed: %+v", after.Account)
	}
}

// TestMoveCopiesDirectAdminCertificate: DirectAdmin's Apache names the
// domain's .cert, or .cert.combined with the chain in it, and .key in the
// user's domains folder. A .cert holds the leaf alone; its chain is the
// .cacert the virtual host names in SSLCACertificateFile, read as the CA
// bundle. A .cert.combined needs none.
func TestMoveCopiesDirectAdminCertificate(t *testing.T) {
	const daConf = "/usr/local/directadmin/data/users/fred/httpd.conf"
	const base = "/usr/local/directadmin/data/users/fred/domains/blog.example.test"
	vhost := func(cert string) string {
		return "# Auto generated apache config file by DirectAdmin version 1.59.5\n<VirtualHost 203.0.113.20:443 >\n\tSSLEngine on\n\tSSLCertificateFile " + cert + "\n\tSSLCertificateKeyFile " + base + ".key\n\tSSLCACertificateFile " + base + ".cacert\n\tServerName www.blog.example.test\n\tServerAlias www.blog.example.test blog.example.test\n\tDocumentRoot /var/www/blog\n</VirtualHost>\n"
	}
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	s, f, m, r := panelSite(t, old, func(f *fakeMigrate) {
		apacheOnly(t, f, daConf, vhost(base+".cert"))
		f.answers[readFile(t, base+".cert")] = p.leaf
		f.answers[readFile(t, base+".key")] = p.key
		f.answers[readFile(t, base+".cacert")] = p.mid
	})
	copyCertificate(t, s, m, r, old)
	for _, file := range []string{base + ".cert", base + ".key", base + ".cacert"} {
		if n := count(f.commands, readFile(t, file)); n != 1 {
			t.Fatalf("%s was read %d times", file, n)
		}
	}

	old = newOldCertificate(t, leafSpec{dns: blogNames})
	p = panelPEMOf(t, old)
	s, f, m, r = panelSite(t, old, func(f *fakeMigrate) {
		apacheOnly(t, f, daConf, vhost(base+".cert.combined"))
		f.answers[readFile(t, base+".cert.combined")] = p.leaf + p.mid
		f.answers[readFile(t, base+".key")] = p.key
	})
	copyCertificate(t, s, m, r, old)
	if count(f.commands, readFile(t, base+".cacert")) != 0 {
		t.Fatal("the .cacert was read beside a .cert.combined")
	}

	// A .cert whose .cacert, named in SSLCACertificateFile, is not there
	// has no chain: the refusal names the file and says what to do, rather
	// than the certificate step refusing the leaf alone as untrusted.
	old = newOldCertificate(t, leafSpec{dns: blogNames})
	p = panelPEMOf(t, old)
	s, _, m, r = panelSite(t, old, func(f *fakeMigrate) {
		apacheOnly(t, f, daConf, vhost(base+".cert"))
		f.answers[readFile(t, base+".cert")] = p.leaf
		f.answers[readFile(t, base+".key")] = p.key
		f.fails[readFile(t, base+".cacert")] = fakeFailure{out: "/usr/bin/head: cannot open '" + base + ".cacert' for reading: No such file or directory", code: 1}
	})
	got, err := s.migrateCertificate(context.Background(), r.Account.ID, MigrateCertificateInput{Migration: m.ID, ExpectedRevision: r.Account.Revision, Reason: "Move a website here"}, "test operator")
	if got.Copied {
		t.Fatalf("no chain: %+v", got)
	}
	sourceRefusal(t, err, p.key, base+".cacert", "It is the file the virtual host names in SSLCACertificateFile", "Put the chain after the certificate in the certificate file on the old server, then try again.")

	// A DirectAdmin file the templates do not write is not read.
	s, f, m, r = panelSite(t, old, func(f *fakeMigrate) {
		apacheOnly(t, f, daConf, vhost("/usr/local/directadmin/data/users/fred/domains/blog.example.test.php.conf"))
	})
	_, err = s.migrateCertificate(context.Background(), r.Account.ID, MigrateCertificateInput{Migration: m.ID, ExpectedRevision: r.Account.Revision, Reason: "Move a website here"}, "test operator")
	sourceRefusal(t, err, p.key, "is outside the folders Sifruno reads certificates from", "Plesk's var/certificates, DirectAdmin's users' domains folders, HestiaCP's users' conf/web/DOMAIN/ssl and VestaCP's users' conf/web/ssl.DOMAIN files")
	if strings.Contains(strings.Join(f.commands, "\n"), ".php.conf") {
		t.Fatal("a file outside the certificate files was read")
	}
}

// hestiaWay is stat's answer over the way to HestiaCP's copy of a site's
// file, as v-add-user and v-add-web-domain-ssl leave it: root's folders,
// the user's data folder and its ssl folder 770, the file 660. bad
// replaces the line of one part.
func hestiaWay(copy string, bad map[string]string) string {
	var b strings.Builder
	parts := strings.Split(strings.TrimPrefix(copy, "/"), "/")
	for i := range parts {
		part := "/" + strings.Join(parts[:i+1], "/")
		line := part + "|directory|root|0|0|755"
		switch {
		case i == len(parts)-1:
			line = part + "|regular file|root|0|0|660"
		case part == "/usr/local/hestia/data/users":
			line = part + "|directory|root|0|0|750"
		case strings.HasPrefix(part, "/usr/local/hestia/data/users/"):
			line = part + "|directory|root|0|0|770"
		}
		if x, ok := bad[part]; ok {
			line = part + "|" + x
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// TestMoveCopiesHestiaCPCertificateFromItsOwnCopy: HestiaCP's nginx names
// the .pem and .key below the user's home, which the user may change. The
// broker reads HestiaCP's own copies in /usr/local/hestia/data instead,
// once stat says root alone may change the way to them, and never reads
// below the home. A way the user owns a folder of, or with a link on it, is
// refused before root reads anything there.
func TestMoveCopiesHestiaCPCertificateFromItsOwnCopy(t *testing.T) {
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
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	s, f, m, r := panelSite(t, old, func(f *fakeMigrate) {
		f.answers[sitesource.NginxDumpCommand] = nginxTLS(t, home+".pem", home+".key")
		f.answers[way(t, ".pem")] = hestiaWay(data+".pem", nil)
		f.answers[way(t, ".key")] = hestiaWay(data+".key", nil)
		// v-add-web-domain-ssl writes the .pem as the .crt, a blank line,
		// and the .ca.
		f.answers[readFile(t, home+".pem")] = p.leaf + "\n" + p.mid
		f.answers[readFile(t, home+".key")] = p.key
	})
	copyCertificate(t, s, m, r, old)
	commands := strings.Join(f.commands, "\n")
	if strings.Contains(commands, "/home/admin/conf") {
		t.Fatalf("a command named the home:\n%s", commands)
	}
	for _, command := range []string{way(t, ".pem"), readFile(t, home+".pem"), way(t, ".key"), readFile(t, home+".key")} {
		if count(f.commands, command) != 1 {
			t.Fatalf("%s ran %d times", command, count(f.commands, command))
		}
	}
	if !strings.HasSuffix(readFile(t, home+".key"), " -- "+data+".key") {
		t.Fatalf("the key is read from %s", readFile(t, home+".key"))
	}
	if i, j := strings.Index(commands, way(t, ".key")), strings.Index(commands, readFile(t, home+".key")); i < 0 || j < i {
		t.Fatal("the key was read before its way was checked")
	}

	for name, bad := range map[string]struct {
		ext, part, line string
	}{
		"the user's data folder is the user's": {".key", "/usr/local/hestia/data/users/admin", "directory|admin|1001|1001|770"},
		"the ssl folder is a link":             {".key", "/usr/local/hestia/data/users/admin/ssl", "symbolic link|root|0|0|777"},
		"the key is a link":                    {".key", data + ".key", "symbolic link|root|0|0|777"},
		"the certificate is the user's":        {".pem", data + ".pem", "regular file|admin|1001|1001|660"},
		"others may write a folder":            {".pem", "/usr/local/hestia", "directory|root|0|0|757"},
		"the user's group may write the data":  {".key", "/usr/local/hestia/data/users/admin", "directory|root|0|1001|770"},
	} {
		t.Run(name, func(t *testing.T) {
			old := newOldCertificate(t, leafSpec{dns: blogNames})
			p := panelPEMOf(t, old)
			s, f, m, r := panelSite(t, old, func(f *fakeMigrate) {
				f.answers[sitesource.NginxDumpCommand] = nginxTLS(t, home+".pem", home+".key")
				for _, ext := range []string{".pem", ".key"} {
					lines := map[string]string{}
					if ext == bad.ext {
						lines[bad.part] = bad.line
					}
					f.answers[way(t, ext)] = hestiaWay(data+ext, lines)
				}
				f.answers[readFile(t, home+".pem")] = p.leaf + p.mid
				f.answers[readFile(t, home+".key")] = p.key
			})
			_, err := s.migrateCertificate(context.Background(), r.Account.ID, MigrateCertificateInput{Migration: m.ID, ExpectedRevision: r.Account.Revision, Reason: "Move a website here"}, "test operator")
			sourceRefusal(t, err, p.key, bad.part+", on the way to HestiaCP's copy of "+home+bad.ext+", is a link, is not a plain folder or file, or a user other than root may change it", "Give it to root and take others' write away on the old server, then try again.")
			if count(f.commands, readFile(t, home+bad.ext)) != 0 {
				t.Fatal("root read the file after its way was refused")
			}
			if strings.Contains(strings.Join(f.commands, "\n"), "/home/admin/conf") {
				t.Fatal("a command named the home")
			}
			if after := recordFor(t, s, r.Account.ID); after.Account.Revision != r.Account.Revision {
				t.Fatalf("the account changed: %+v", after.Account)
			}
		})
	}

	// A copy that is not there (HestiaCP keeps none for the domain) is
	// said so, and nothing is read.
	s, f, m, r = panelSite(t, old, func(f *fakeMigrate) {
		f.answers[sitesource.NginxDumpCommand] = nginxTLS(t, home+".pem", home+".key")
		f.fails[way(t, ".pem")] = fakeFailure{out: "/usr/bin/stat: cannot statx '" + data + ".pem': No such file or directory", code: 1}
	})
	_, err := s.migrateCertificate(context.Background(), r.Account.ID, MigrateCertificateInput{Migration: m.ID, ExpectedRevision: r.Account.Revision, Reason: "Move a website here"}, "test operator")
	sourceRefusal(t, err, p.key, "HestiaCP's copy "+data+".pem of "+home+".pem, or a folder on its way, is not on the old server.")
	if count(f.commands, readFile(t, home+".pem")) != 0 {
		t.Fatal("root read a file whose way is not there")
	}

	// A file in the ssl folder below another domain's, or another user's,
	// is not read at all.
	for _, file := range []string{"/home/admin/conf/web/blog.example.test/ssl/other.example.test.pem", "/home/admin/conf/web/blog.example.test/ssl/../ssl/blog.example.test.pem", "/home/admin/conf/web/blog.example.test/ssl/blog.example.test.crt.bak"} {
		s, f, m, r = panelSite(t, old, func(f *fakeMigrate) {
			f.answers[sitesource.NginxDumpCommand] = nginxTLS(t, file, home+".key")
		})
		_, err := s.migrateCertificate(context.Background(), r.Account.ID, MigrateCertificateInput{Migration: m.ID, ExpectedRevision: r.Account.Revision, Reason: "Move a website here"}, "test operator")
		sourceRefusal(t, err, p.key, "The certificate file "+file+" is outside the folders Sifruno reads certificates from")
		if strings.Contains(strings.Join(f.commands, "\n"), "/hestia/") {
			t.Fatalf("%s: a command ran for it", file)
		}
	}
}
