package sitesource

import (
	"strings"
	"testing"
)

// The virtual hosts below name a certificate's chain the ways mod_ssl
// takes it (apacheSite cites httpd's modules/ssl): SSLCertificateChainFile,
// SSLCACertificateFile and SSLCACertificatePath. HestiaCP's Apache
// template names its .ca in SSLCertificateChainFile when the domain has
// one (install/deb/templates/web/apache2/php-fpm/default.stpl,
// github.com/hestiacp/hestiacp), DirectAdmin's names its .cacert in
// SSLCACertificateFile (daTLSFile cites a generated httpd.conf).

const chainConf = "/etc/httpd/conf.d/example.com.conf"

// chainSite parses one virtual host for example.com with lines in it.
func chainSite(t *testing.T, lines string) ApacheSite {
	t.Helper()
	sites, err := ParseApache(chainConf, []byte("<VirtualHost *:443>\nServerName example.com\nDocumentRoot /var/www/example.com\nSSLEngine on\n"+lines+"</VirtualHost>\n"))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	return sites[0]
}

// TestApacheChainAndCAFilesAreCarried: the chain file and the CA file are
// carried apart, each as the virtual host names it, so the copy can tell
// which one mod_ssl sent the chain from. Neither stops the site moving,
// and neither alone, without a certificate, makes one.
func TestApacheChainAndCAFilesAreCarried(t *testing.T) {
	const cert, key = "/etc/pki/tls/certs/example.com.crt", "/etc/pki/tls/private/example.com.key"
	const chain, ca = "/etc/pki/tls/certs/example.com-chain.crt", "/etc/pki/tls/certs/ca-bundle.crt"
	files := "SSLCertificateFile " + cert + "\nSSLCertificateKeyFile " + key + "\n"
	for _, tc := range []struct {
		name, lines string
		want        TLSFiles
	}{
		{"both", files + "SSLCertificateChainFile " + chain + "\nSSLCACertificateFile " + ca + "\n", TLSFiles{Certificate: cert, Key: key, Chain: chain, CA: ca}},
		{"both, the CA file first", "SSLCACertificateFile " + ca + "\n" + files + "SSLCertificateChainFile " + chain + "\n", TLSFiles{Certificate: cert, Key: key, Chain: chain, CA: ca}},
		{"the chain file alone", files + "SSLCertificateChainFile " + chain + "\n", TLSFiles{Certificate: cert, Key: key, Chain: chain}},
		{"the CA file alone", files + "SSLCACertificateFile " + ca + "\n", TLSFiles{Certificate: cert, Key: key, CA: ca}},
		// mod_ssl keeps the last of a line given twice.
		{"the last chain file", files + "SSLCertificateChainFile /etc/pki/tls/certs/old-chain.crt\nSSLCertificateChainFile " + chain + "\n", TLSFiles{Certificate: cert, Key: key, Chain: chain}},
		{"inside IfModule", "<IfModule mod_ssl.c>\n" + files + "SSLCertificateChainFile " + chain + "\n</IfModule>\n", TLSFiles{Certificate: cert, Key: key, Chain: chain}},
		{"neither", files, TLSFiles{Certificate: cert, Key: key}},
	} {
		s := chainSite(t, tc.lines)
		if len(s.Refused) != 0 || len(s.Notes) != 0 {
			t.Errorf("%s: refused %s, notes %s", tc.name, items(s.Refused), items(s.Notes))
		}
		if s.TLS == nil || *s.TLS != tc.want {
			t.Errorf("%s: %+v", tc.name, s.TLS)
		}
	}
	if s := chainSite(t, "SSLCertificateChainFile "+chain+"\nSSLCACertificateFile "+ca+"\n"); s.TLS != nil || len(s.Refused) != 0 {
		t.Errorf("a chain without a certificate: %+v %s", s.TLS, items(s.Refused))
	}
	// Asking visitors for certificates is refused as before, whatever CA
	// file it checks them against.
	s := chainSite(t, files+"SSLCACertificateFile "+ca+"\nSSLVerifyClient require\n")
	if !strings.Contains(items(s.Refused), "SSLVerifyClient: certificates asked of visitors are not converted") {
		t.Errorf("client certificates: %s", items(s.Refused))
	}
}

// TestApacheCACertificatePathIsANote: a CA folder is not read. Without a
// chain file, Apache may have built the chain from it, so the plan says
// so and what to do; with a chain file, or without a certificate, it
// changes nothing and says nothing. The site moves either way.
func TestApacheCACertificatePathIsANote(t *testing.T) {
	files := "SSLCertificateFile /etc/pki/tls/certs/example.com.crt\nSSLCertificateKeyFile /etc/pki/tls/private/example.com.key\n"
	s := chainSite(t, files+"SSLCACertificatePath /etc/ssl/certs\n")
	if len(s.Refused) != 0 || len(s.Notes) != 1 {
		t.Fatalf("refused %s, notes %s", items(s.Refused), items(s.Notes))
	}
	want := chainConf + " line 7: SSLCACertificatePath /etc/ssl/certs: Sifruno does not read the certificates in this folder. If the certificate file holds no chain and SSLCACertificateFile does not hold it either, Apache may have built the certificate's chain from this folder, and then the certificate is not copied. To carry it, put the chain after the certificate in its file on the old server."
	if items(s.Notes) != want {
		t.Errorf("note %q", items(s.Notes))
	}
	if s.TLS == nil || s.TLS.Chain != "" || s.TLS.CA != "" {
		t.Errorf("the folder was carried as a file: %+v", s.TLS)
	}
	s = chainSite(t, files+"SSLCACertificatePath /etc/ssl/certs\nSSLCertificateChainFile /etc/pki/tls/certs/example.com-chain.crt\n")
	if len(s.Refused) != 0 || len(s.Notes) != 0 {
		t.Errorf("with a chain file: refused %s, notes %s", items(s.Refused), items(s.Notes))
	}
	s = chainSite(t, "SSLCACertificatePath /etc/ssl/certs\n")
	if len(s.Refused) != 0 || len(s.Notes) != 0 || s.TLS != nil {
		t.Errorf("without a certificate: refused %s, notes %s, %+v", items(s.Refused), items(s.Notes), s.TLS)
	}
}

// TestHestiaCPApacheChainIsReadFromItsOwnCopy: HestiaCP's Apache-only
// site names the domain's .crt, .key and .ca below the home; the .ca, the
// chain, is read from HestiaCP's own copy after its way is checked, as the
// certificate and key are (TLSRead).
func TestHestiaCPApacheChainIsReadFromItsOwnCopy(t *testing.T) {
	sites, err := ParseApache("/etc/apache2/conf.d/domains/example.com.ssl.conf", []byte(hestiaApacheSSL))
	if err != nil {
		t.Fatal(err)
	}
	all := ServerSites(nil, sites, nil)
	if len(all) != 1 || !all[0].Movable() {
		t.Fatalf("sites = %+v", all)
	}
	const home = "/home/admin/conf/web/example.com/ssl/example.com"
	if tls := all[0].TLS; tls == nil || *tls != (TLSFiles{Certificate: home + ".crt", Key: home + ".key", Chain: home + ".ca"}) {
		t.Fatalf("tls = %+v", tls)
	}
	read, check, err := TLSRead(home + ".ca")
	if err != nil || !check || read != "/usr/local/hestia/data/users/admin/ssl/example.com.ca" {
		t.Fatalf("the chain is read from %q (check %t): %v", read, check, err)
	}
}
