package sitesource

import (
	"errors"
	"strings"
	"testing"
)

// The certificate files below are where the hosting panels keep a site's
// certificate, from public sources only (server.go's pleskTLSDirs,
// daTLSFile and hestiaTLSFile cite them): Plesk's generated names in its
// var/certificates folder, DirectAdmin's per-domain files in a user's
// domains folder, and HestiaCP's per-domain ssl folder below the home.

const headTLS = "/usr/bin/head -c 65537 -- "

// TestPanelCertificateFilesAreRead: a certificate or key in Plesk's or a
// DirectAdmin user's folder is read where the block names it, as one in
// /etc/letsencrypt is; HestiaCP's below a home is read from HestiaCP's own
// copy, never from the home.
func TestPanelCertificateFilesAreRead(t *testing.T) {
	for _, file := range []string{
		"/etc/letsencrypt/live/example.com/fullchain.pem",
		"/etc/pki/tls/private/example.com.key",
		"/usr/local/psa/var/certificates/cert-AbC123",
		"/usr/local/psa/var/certificates/scfXyZ987",
		"/opt/psa/var/certificates/cert-4uznHW",
		"/usr/local/directadmin/data/users/fred/domains/example.com.cert",
		"/usr/local/directadmin/data/users/fred/domains/example.com.cert.combined",
		"/usr/local/directadmin/data/users/fred/domains/example.com.key",
		"/usr/local/directadmin/data/users/fred/domains/example.com.cacert",
		"/usr/local/directadmin/data/users/fred/domains/example.com.ca",
		"/usr/local/directadmin/data/users/fred/domains/example.com.combined",
	} {
		read, check, err := TLSRead(file)
		if err != nil || read != file || check {
			t.Errorf("%s: read %q check %v: %v", file, read, check, err)
		}
		if command, err := TLSFileCommand(file); err != nil || command != headTLS+file {
			t.Errorf("%s: %q %v", file, command, err)
		}
		if _, err := TLSPathCommand(file); !errors.Is(err, ErrServer) {
			t.Errorf("%s needs no check, but has one: %v", file, err)
		}
	}
	for file, copy := range map[string]string{
		"/home/admin/conf/web/example.com/ssl/example.com.pem":           "/usr/local/hestia/data/users/admin/ssl/example.com.pem",
		"/home/admin/conf/web/example.com/ssl/example.com.key":           "/usr/local/hestia/data/users/admin/ssl/example.com.key",
		"/home/admin/conf/web/example.com/ssl/example.com.crt":           "/usr/local/hestia/data/users/admin/ssl/example.com.crt",
		"/home/shop_1/conf/web/shop.example.com/ssl/shop.example.com.ca": "/usr/local/hestia/data/users/shop_1/ssl/shop.example.com.ca",
	} {
		read, check, err := TLSRead(file)
		if err != nil || read != copy || !check {
			t.Errorf("%s: read %q check %v: %v", file, read, check, err)
		}
		command, err := TLSFileCommand(file)
		if err != nil || command != headTLS+copy || strings.Contains(command, "/home/") {
			t.Errorf("%s: %q %v", file, command, err)
		}
	}
}

// TestCertificateFilesElsewhereAreRefused: every other path stays refused,
// as before: outside the folders, a prefix of one, a folder below Plesk's
// or a DirectAdmin user's own, "..", odd characters, and HestiaCP-like
// paths that are not HestiaCP's file for that domain.
func TestCertificateFilesElsewhereAreRefused(t *testing.T) {
	for _, bad := range []string{
		"/etc/shadow",
		"/root/example.com.key",
		"/var/www/blog/example.com.key",
		"/etc/letsencrypt/../shadow",
		"/etc/letsencrypt/live//example.com/privkey.pem",
		"/usr/local/psa/var/certificates",
		"/usr/local/psa/var/certificates/",
		"/usr/local/psa/var/certificates-evil/cert-AbC123",
		"/usr/local/psa/var/certificatesX",
		"/usr/local/psa/var/certificates/old/cert-AbC123",
		"/usr/local/psa/var/certificates/../../../../etc/shadow",
		"/usr/local/psa/var/certificates/cert AbC123",
		"/usr/local/psa/var/certificates/$(id)",
		"/opt/psa/var/certificates/./cert-4uznHW",
		"/opt/psa/var/cert-4uznHW",
		"/usr/local/directadmin/data/users/fred/httpd.conf",
		"/usr/local/directadmin/data/users/fred/domains/../httpd.conf",
		"/usr/local/directadmin/data/users/fred/domains-evil/example.com.key",
		"/usr/local/directadmin/data/users/fred/domains/old/example.com.key",
		"/usr/local/directadmin/data/users/fred/domains/example.com.conf",
		"/usr/local/directadmin/data/users/fred/php/example.com.key",
		"/usr/local/directadmin/data/users/Fred/domains/example.com.key",
		"/usr/local/directadmin/data/users/fred/domains/.key",
		"/usr/local/directadmin/conf/cakey.pem",
		"/home/admin/conf/web/example.com/ssl/other.example.com.key",
		"/home/admin/conf/web/example.com/ssl/example.com.conf",
		"/home/admin/conf/web/example.com/ssl/sub/example.com.key",
		"/home/admin/conf/web/example.com/ssl/../ssl/example.com.key",
		// VestaCP's /home/admin/conf/web/ssl.example.com.key is read from
		// VestaCP's copy now (vestatls_test.go); its name in HestiaCP's
		// domain folder is neither panel's.
		"/home/admin/conf/web/example.com/ssl.example.com.key",
		"/home/admin/conf/mail/example.com/ssl/example.com.key",
		"/home/admin/web/example.com/ssl/example.com.key",
		"/home/Admin/conf/web/example.com/ssl/example.com.key",
		"/home/admin/conf/web/EXAMPLE.com/ssl/EXAMPLE.com.key",
		"/home/admin/conf/web/localhost/ssl/localhost.key",
		"/home/admin/x/conf/web/example.com/ssl/example.com.key",
		"/usr/local/hestia/data/users/admin/ssl/example.com.key",
	} {
		if read, _, err := TLSRead(bad); !errors.Is(err, ErrServer) {
			t.Errorf("%q is read (as %q)", bad, read)
		}
		if command, err := TLSFileCommand(bad); err == nil {
			t.Errorf("%q is read: %s", bad, command)
		}
		if command, err := TLSPathCommand(bad); err == nil {
			t.Errorf("%q is checked: %s", bad, command)
		}
	}
}

// hestiaKey is HestiaCP's key file for example.com of admin, and
// hestiaPath the stat answer for the way to HestiaCP's copy of it as
// HestiaCP makes it (TLSRead cites the modes).
const hestiaKey = "/home/admin/conf/web/example.com/ssl/example.com.key"

const hestiaPath = "/usr|directory|root|0|0|755\n" +
	"/usr/local|directory|root|0|0|755\n" +
	"/usr/local/hestia|directory|root|0|0|755\n" +
	"/usr/local/hestia/data|directory|root|0|0|755\n" +
	"/usr/local/hestia/data/users|directory|root|0|0|750\n" +
	"/usr/local/hestia/data/users/admin|directory|root|0|0|770\n" +
	"/usr/local/hestia/data/users/admin/ssl|directory|root|0|0|770\n" +
	"/usr/local/hestia/data/users/admin/ssl/example.com.key|regular file|root|0|0|660\n"

// TestHestiaCPCopyIsCheckedBeforeRootReadsIt: root reads HestiaCP's copy
// only when every folder on its way and the file are root's, none a link,
// and nobody but root may write them. A folder the website's user owns, a
// link anywhere on the way, or write for others is refused, naming the
// part; so is a group write by a group other than root's.
func TestHestiaCPCopyIsCheckedBeforeRootReadsIt(t *testing.T) {
	command, err := TLSPathCommand(hestiaKey)
	want := "/usr/bin/stat -c '%n|%F|%U|%u|%g|%a' -- /usr /usr/local /usr/local/hestia /usr/local/hestia/data /usr/local/hestia/data/users /usr/local/hestia/data/users/admin /usr/local/hestia/data/users/admin/ssl /usr/local/hestia/data/users/admin/ssl/example.com.key"
	if err != nil || command != want {
		t.Fatalf("command %q: %v", command, err)
	}
	if err := ParseTLSPath([]byte(hestiaPath), hestiaKey); err != nil {
		t.Fatalf("HestiaCP's own modes refused: %v", err)
	}
	empty := strings.Replace(hestiaPath, "|regular file|", "|regular empty file|", 1)
	if err := ParseTLSPath([]byte(empty), hestiaKey); err != nil {
		t.Fatalf("an empty file refused: %v", err)
	}
	for name, c := range map[string]struct{ from, to, part string }{
		"a folder the user owns":            {"/usr/local/hestia/data/users/admin|directory|root|0|0|770", "/usr/local/hestia/data/users/admin|directory|admin|1000|1000|700", "/usr/local/hestia/data/users/admin"},
		"a file the user owns":              {"example.com.key|regular file|root|0|0|660", "example.com.key|regular file|admin|1000|0|600", "/usr/local/hestia/data/users/admin/ssl/example.com.key"},
		"a link on the way":                 {"/usr/local/hestia/data/users/admin/ssl|directory|root|0|0|770", "/usr/local/hestia/data/users/admin/ssl|symbolic link|root|0|0|777", "/usr/local/hestia/data/users/admin/ssl"},
		"the file a link":                   {"example.com.key|regular file|root|0|0|660", "example.com.key|symbolic link|root|0|0|777", "/usr/local/hestia/data/users/admin/ssl/example.com.key"},
		"a folder others may write":         {"/usr/local/hestia|directory|root|0|0|755", "/usr/local/hestia|directory|root|0|0|757", "/usr/local/hestia"},
		"a folder another group may write":  {"/usr/local/hestia/data/users|directory|root|0|0|750", "/usr/local/hestia/data/users|directory|root|0|1000|770", "/usr/local/hestia/data/users"},
		"a file another group may write":    {"example.com.key|regular file|root|0|0|660", "example.com.key|regular file|root|0|33|660", "/usr/local/hestia/data/users/admin/ssl/example.com.key"},
		"a sticky folder others may write":  {"/usr/local|directory|root|0|0|755", "/usr/local|directory|root|0|0|1777", "/usr/local"},
		"a file where a folder should be":   {"/usr/local/hestia/data|directory|root|0|0|755", "/usr/local/hestia/data|regular file|root|0|0|644", "/usr/local/hestia/data"},
		"a folder where the file should be": {"example.com.key|regular file|root|0|0|660", "example.com.key|directory|root|0|0|700", "/usr/local/hestia/data/users/admin/ssl/example.com.key"},
	} {
		answer := strings.Replace(hestiaPath, c.from, c.to, 1)
		if answer == hestiaPath {
			t.Fatalf("%s: the fixture did not change", name)
		}
		var changeable *PathError
		if err := ParseTLSPath([]byte(answer), hestiaKey); !errors.As(err, &changeable) || changeable.Folder != c.part {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The first part that fails is the one named.
	two := strings.Replace(strings.Replace(hestiaPath, "/usr/local|directory|root|0|0|755", "/usr/local|directory|root|0|0|777", 1), "/usr/local/hestia|directory|root|0|0|755", "/usr/local/hestia|symbolic link|root|0|0|777", 1)
	var changeable *PathError
	if err := ParseTLSPath([]byte(two), hestiaKey); !errors.As(err, &changeable) || changeable.Folder != "/usr/local" {
		t.Errorf("two parts: %v", err)
	}
	for name, answer := range map[string]string{
		"no final newline":      strings.TrimSuffix(hestiaPath, "\n"),
		"a part missing":        strings.Replace(hestiaPath, "/usr/local/hestia/data|directory|root|0|0|755\n", "", 1),
		"another path":          strings.Replace(hestiaPath, "/usr/local/hestia/data|", "/usr/local/other/data|", 1),
		"a field missing":       strings.Replace(hestiaPath, "/usr|directory|root|0|0|755", "/usr|directory|root|0|755", 1),
		"root by another name":  strings.Replace(hestiaPath, "/usr|directory|root|0|0|755", "/usr|directory|toor|0|0|755", 1),
		"a number with a sign":  strings.Replace(hestiaPath, "/usr|directory|root|0|0|755", "/usr|directory|root|+0|0|755", 1),
		"a mode not in octal":   strings.Replace(hestiaPath, "/usr|directory|root|0|0|755", "/usr|directory|root|0|0|9z", 1),
		"an owner without name": strings.Replace(hestiaPath, "/usr|directory|root|0|0|755", "/usr|directory|UNKNOWN|1234|0|755", 1),
	} {
		if err := ParseTLSPath([]byte(answer), hestiaKey); !errors.Is(err, ErrServer) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An answer is judged for the file it was asked about only.
	if err := ParseTLSPath([]byte(hestiaPath), "/home/admin/conf/web/example.com/ssl/example.com.pem"); !errors.Is(err, ErrServer) {
		t.Errorf("another file's answer: %v", err)
	}
	if err := ParseTLSPath([]byte(hestiaPath), "/etc/letsencrypt/live/example.com/privkey.pem"); !errors.Is(err, ErrServer) {
		t.Errorf("a file that needs no check: %v", err)
	}
}

// TestApacheKeyComesFromTheCertificateFile: a virtual host with
// SSLCertificateFile and no SSLCertificateKeyFile, as Plesk writes, has
// its key in the certificate file, as mod_ssl reads it. A key line of its
// own still wins, and a key without a certificate is no certificate.
func TestApacheKeyComesFromTheCertificateFile(t *testing.T) {
	vhost := func(lines string) *TLSFiles {
		t.Helper()
		sites, err := ParseApache("/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf", []byte("<VirtualHost 203.0.113.5:443>\nServerName example.com\nDocumentRoot /var/www/vhosts/example.com/httpdocs\nSSLEngine on\n"+lines+"</VirtualHost>\n"))
		if err != nil || len(sites) != 1 || len(sites[0].Refused) != 0 {
			t.Fatalf("%v %+v", err, sites)
		}
		return sites[0].TLS
	}
	plesk := "/usr/local/psa/var/certificates/cert-AbC123"
	if tls := vhost("SSLCertificateFile " + plesk + "\nSSLCACertificateFile /usr/local/psa/var/certificates/cert-Ca7890\n"); tls == nil || *tls != (TLSFiles{Certificate: plesk, Key: plesk, CA: "/usr/local/psa/var/certificates/cert-Ca7890"}) {
		t.Errorf("certificate alone: %+v", tls)
	}
	da := "/usr/local/directadmin/data/users/fred/domains/example.com"
	if tls := vhost("SSLCertificateFile " + da + ".cert.combined\nSSLCertificateKeyFile " + da + ".key\nSSLCACertificateFile " + da + ".cacert\n"); tls == nil || *tls != (TLSFiles{Certificate: da + ".cert.combined", Key: da + ".key", CA: da + ".cacert"}) {
		t.Errorf("certificate and key: %+v", tls)
	}
	if tls := vhost("SSLCertificateKeyFile " + da + ".key\n"); tls == nil || tls.Certificate != "" {
		t.Errorf("a key alone: %+v", tls)
	}
	if tls := vhost(""); tls != nil {
		t.Errorf("no certificate: %+v", tls)
	}
	// Plesk's Apache-only site carries its certificate file as both.
	sites := ServerSites(nil, mustApache(t, "<VirtualHost 203.0.113.5:443>\nServerName example.com\nDocumentRoot /var/www/vhosts/example.com/httpdocs\nSSLEngine on\nSSLVerifyClient none\nSSLCertificateFile "+plesk+"\n</VirtualHost>\n"), nil)
	if len(sites) != 1 || !sites[0].Movable() || sites[0].TLS == nil || *sites[0].TLS != (TLSFiles{Certificate: plesk, Key: plesk}) {
		t.Fatalf("sites = %+v", sites)
	}
	if _, err := TLSFileCommand(sites[0].TLS.Key); err != nil {
		t.Fatalf("its key is not read: %v", err)
	}
}

func mustApache(t *testing.T, text string) []ApacheSite {
	t.Helper()
	sites, err := ParseApache("/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return sites
}
