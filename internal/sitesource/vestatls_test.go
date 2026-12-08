package sitesource

import (
	"errors"
	"strings"
	"testing"
)

// VestaCP's web templates name a domain's certificate files below the
// user's home as /home/USER/conf/web/ssl.DOMAIN.EXT, and VestaCP keeps its
// own copy in /usr/local/vesta/data/users/USER/ssl/DOMAIN.EXT (server.go's
// vestaTLSFile, vestaData and TLSRead cite VestaCP's source). The paths
// and modes below are the ones that source writes; no VestaCP server was
// run.

// TestVestaCPCertificateFilesAreReadFromItsCopy: each file VestaCP's
// templates name below a home is read from VestaCP's own copy of it,
// after a check, and no command names the home.
func TestVestaCPCertificateFilesAreReadFromItsCopy(t *testing.T) {
	for file, copy := range map[string]string{
		"/home/admin/conf/web/ssl.example.com.crt":           "/usr/local/vesta/data/users/admin/ssl/example.com.crt",
		"/home/admin/conf/web/ssl.example.com.key":           "/usr/local/vesta/data/users/admin/ssl/example.com.key",
		"/home/admin/conf/web/ssl.example.com.pem":           "/usr/local/vesta/data/users/admin/ssl/example.com.pem",
		"/home/admin/conf/web/ssl.example.com.ca":            "/usr/local/vesta/data/users/admin/ssl/example.com.ca",
		"/home/shop_1/conf/web/ssl.shop.example.com.key":     "/usr/local/vesta/data/users/shop_1/ssl/shop.example.com.key",
		"/home/web-user/conf/web/ssl.xn--bcher-kva.ch.pem":   "/usr/local/vesta/data/users/web-user/ssl/xn--bcher-kva.ch.pem",
		"/home/admin/conf/web/ssl.example.ca.ca":             "/usr/local/vesta/data/users/admin/ssl/example.ca.ca",
		"/home/admin/conf/web/ssl.example.ca.key":            "/usr/local/vesta/data/users/admin/ssl/example.ca.key",
		"/home/_svc/conf/web/ssl.a-b.example-domain.net.crt": "/usr/local/vesta/data/users/_svc/ssl/a-b.example-domain.net.crt",
	} {
		read, check, err := TLSRead(file)
		if err != nil || read != copy || !check {
			t.Errorf("%s: read %q check %v: %v", file, read, check, err)
		}
		if panel := TLSCopyPanel(read); panel != "VestaCP" {
			t.Errorf("%s: the copy %q is named %q", file, read, panel)
		}
		command, err := TLSFileCommand(file)
		if err != nil || command != headTLS+copy || strings.Contains(command, "/home/") {
			t.Errorf("%s: %q %v", file, command, err)
		}
		command, err = TLSPathCommand(file)
		if err != nil || strings.Contains(command, "/home/") || !strings.HasSuffix(command, " "+copy) {
			t.Errorf("%s: checked with %q: %v", file, command, err)
		}
	}
}

// TestHestiaCPCurrentLayoutStillReadsHestiaCPsCopy: the layout HestiaCP
// has written since 1.0.1 still maps to HestiaCP's copy, and the same user
// and domain in VestaCP's older layout to VestaCP's, never the other way.
func TestHestiaCPCurrentLayoutStillReadsHestiaCPsCopy(t *testing.T) {
	for _, ext := range []string{"crt", "key", "pem", "ca"} {
		hestia := "/home/admin/conf/web/example.com/ssl/example.com." + ext
		vesta := "/home/admin/conf/web/ssl.example.com." + ext
		read, check, err := TLSRead(hestia)
		if err != nil || !check || read != "/usr/local/hestia/data/users/admin/ssl/example.com."+ext || TLSCopyPanel(read) != "HestiaCP" {
			t.Errorf("%s: read %q check %v: %v", hestia, read, check, err)
		}
		read, check, err = TLSRead(vesta)
		if err != nil || !check || read != "/usr/local/vesta/data/users/admin/ssl/example.com."+ext || TLSCopyPanel(read) != "VestaCP" {
			t.Errorf("%s: read %q check %v: %v", vesta, read, check, err)
		}
	}
	// A file read where the block names it is no panel's copy.
	for _, read := range []string{
		"",
		"/etc/letsencrypt/live/example.com/privkey.pem",
		"/usr/local/psa/var/certificates/cert-AbC123",
		"/usr/local/directadmin/data/users/fred/domains/example.com.key",
		"/usr/local/vesta/data/users",
		"/usr/local/vestacp/data/users/admin/ssl/example.com.key",
		"/usr/local/hestia/data/user/admin/ssl/example.com.key",
	} {
		if panel := TLSCopyPanel(read); panel != "" {
			t.Errorf("%q is named %q's copy", read, panel)
		}
	}
}

// TestVestaCPLikeFilesElsewhereAreRefused: a name in VestaCP's layout is
// read only for a valid user and a valid domain, with one of the four
// extensions, directly in the user's conf/web; anything else is refused
// before any command is made for it.
func TestVestaCPLikeFilesElsewhereAreRefused(t *testing.T) {
	for _, bad := range []string{
		// Not a user name useradd takes.
		"/home/Admin/conf/web/ssl.example.com.key",
		"/home/1admin/conf/web/ssl.example.com.key",
		"/home/ad.min/conf/web/ssl.example.com.key",
		"/home/" + strings.Repeat("a", 33) + "/conf/web/ssl.example.com.key",
		// Not a domain.
		"/home/admin/conf/web/ssl.localhost.key",
		"/home/admin/conf/web/ssl.user.key", // VestaCP's Let's Encrypt account key is ssl/user.key
		"/home/admin/conf/web/ssl.le.conf",
		"/home/admin/conf/web/ssl.EXAMPLE.com.key",
		"/home/admin/conf/web/ssl.-example.com.key",
		"/home/admin/conf/web/ssl.example-.com.key",
		"/home/admin/conf/web/ssl.example..com.key",
		"/home/admin/conf/web/ssl..example.com.key",
		"/home/admin/conf/web/ssl.example.com..key",
		"/home/admin/conf/web/ssl..key",
		"/home/admin/conf/web/ssl.key",
		"/home/admin/conf/web/ssl.ca",
		"/home/admin/conf/web/ssl." + strings.Repeat("a", 64) + ".com.key",
		"/home/admin/conf/web/ssl.example_1.com.key",
		"/home/admin/conf/web/ssl.пример.рф.key",
		// Not the name VestaCP gives the file.
		"/home/admin/conf/web/example.com.key",
		"/home/admin/conf/web/sslexample.com.key",
		"/home/admin/conf/web/ssl-example.com.key",
		"/home/admin/conf/web/SSL.example.com.key",
		"/home/admin/conf/web/ssl.example.com.KEY",
		"/home/admin/conf/web/ssl.example.com.conf",
		"/home/admin/conf/web/ssl.example.com.crt.bak",
		"/home/admin/conf/web/ssl.example.com",
		"/home/admin/conf/web/example.com.nginx.ssl.conf",
		// Another folder, or extra parts on the way.
		"/home/admin/conf/mail/ssl.example.com.key",
		"/home/admin/conf/ssl.example.com.key",
		"/home/admin/web/ssl.example.com.key",
		"/home/admin/conf/web/sub/ssl.example.com.key",
		"/home/admin/conf/web/ssl.example.com/ssl.example.com.key",
		"/home/admin/x/conf/web/ssl.example.com.key",
		"/home/conf/web/ssl.example.com.key",
		"/srv/admin/conf/web/ssl.example.com.key",
		// Not a plain path.
		"/home/admin/conf/web/../web/ssl.example.com.key",
		"/home/admin/conf/web/./ssl.example.com.key",
		"/home/admin/conf//web/ssl.example.com.key",
		"/home/admin/conf/web/ssl.example.com.key/",
		"/home/admin/../other/conf/web/ssl.example.com.key",
		"/home/admin/conf/web/ssl.example.com.key/../../../../../etc/shadow",
		"home/admin/conf/web/ssl.example.com.key",
		"/home/admin/conf/web/ssl.$(id).com.key",
		"/home/admin/conf/web/ssl.example.com.key\n",
		"/home/admin/conf/web/ssl.example com.key",
		// VestaCP's copy itself is read only for the file a block names.
		"/usr/local/vesta/data/users/admin/ssl/example.com.key",
		"/usr/local/vesta/data/users/admin/ssl/user.key",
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
		if err := ParseTLSPath([]byte(vestaPath), bad); !errors.Is(err, ErrServer) {
			t.Errorf("%q: an answer is judged: %v", bad, err)
		}
	}
}

// vestaKey is VestaCP's key file for example.com of admin, and vestaPath
// the stat answer for the way to VestaCP's copy of it as VestaCP makes it
// (TLSRead cites the modes).
const vestaKey = "/home/admin/conf/web/ssl.example.com.key"

const vestaPath = "/usr|directory|root|0|0|755\n" +
	"/usr/local|directory|root|0|0|755\n" +
	"/usr/local/vesta|directory|root|0|0|755\n" +
	"/usr/local/vesta/data|directory|root|0|0|755\n" +
	"/usr/local/vesta/data/users|directory|root|0|0|750\n" +
	"/usr/local/vesta/data/users/admin|directory|root|0|0|770\n" +
	"/usr/local/vesta/data/users/admin/ssl|directory|root|0|0|770\n" +
	"/usr/local/vesta/data/users/admin/ssl/example.com.key|regular file|root|0|0|660\n"

// TestVestaCPCopyIsCheckedBeforeRootReadsIt: root reads VestaCP's copy
// only when every folder on its way and the file are root's, none a link,
// and nobody but root may write them, as HestiaCP's.
func TestVestaCPCopyIsCheckedBeforeRootReadsIt(t *testing.T) {
	command, err := TLSPathCommand(vestaKey)
	want := "/usr/bin/stat -c '%n|%F|%U|%u|%g|%a' -- /usr /usr/local /usr/local/vesta /usr/local/vesta/data /usr/local/vesta/data/users /usr/local/vesta/data/users/admin /usr/local/vesta/data/users/admin/ssl /usr/local/vesta/data/users/admin/ssl/example.com.key"
	if err != nil || command != want {
		t.Fatalf("command %q: %v", command, err)
	}
	if err := ParseTLSPath([]byte(vestaPath), vestaKey); err != nil {
		t.Fatalf("VestaCP's own modes refused: %v", err)
	}
	// v-change-web-domain-sslcert copies a new certificate in without
	// chmod, so its mode is what root's umask left; read-only for the
	// others still passes.
	for _, mode := range []string{"644", "600", "640", "400"} {
		answer := strings.Replace(vestaPath, "example.com.key|regular file|root|0|0|660", "example.com.key|regular file|root|0|0|"+mode, 1)
		if err := ParseTLSPath([]byte(answer), vestaKey); err != nil {
			t.Errorf("mode %s refused: %v", mode, err)
		}
	}
	empty := strings.Replace(vestaPath, "|regular file|", "|regular empty file|", 1)
	if err := ParseTLSPath([]byte(empty), vestaKey); err != nil {
		t.Fatalf("an empty file refused: %v", err)
	}
	for name, c := range map[string]struct{ from, to, part string }{
		"the panel folder the user's":       {"/usr/local/vesta|directory|root|0|0|755", "/usr/local/vesta|directory|admin|1000|1000|755", "/usr/local/vesta"},
		"a folder the user owns":            {"/usr/local/vesta/data/users/admin|directory|root|0|0|770", "/usr/local/vesta/data/users/admin|directory|admin|1000|1000|700", "/usr/local/vesta/data/users/admin"},
		"a file the user owns":              {"example.com.key|regular file|root|0|0|660", "example.com.key|regular file|admin|1000|0|600", "/usr/local/vesta/data/users/admin/ssl/example.com.key"},
		"a link on the way":                 {"/usr/local/vesta/data/users/admin/ssl|directory|root|0|0|770", "/usr/local/vesta/data/users/admin/ssl|symbolic link|root|0|0|777", "/usr/local/vesta/data/users/admin/ssl"},
		"the panel folder a link":           {"/usr/local/vesta|directory|root|0|0|755", "/usr/local/vesta|symbolic link|root|0|0|777", "/usr/local/vesta"},
		"the file a link":                   {"example.com.key|regular file|root|0|0|660", "example.com.key|symbolic link|root|0|0|777", "/usr/local/vesta/data/users/admin/ssl/example.com.key"},
		"a folder others may write":         {"/usr/local/vesta/data|directory|root|0|0|755", "/usr/local/vesta/data|directory|root|0|0|757", "/usr/local/vesta/data"},
		"the file others may write":         {"example.com.key|regular file|root|0|0|660", "example.com.key|regular file|root|0|0|662", "/usr/local/vesta/data/users/admin/ssl/example.com.key"},
		"a folder another group may write":  {"/usr/local/vesta/data/users|directory|root|0|0|750", "/usr/local/vesta/data/users|directory|root|0|1000|770", "/usr/local/vesta/data/users"},
		"the admin group may write the ssl": {"/usr/local/vesta/data/users/admin/ssl|directory|root|0|0|770", "/usr/local/vesta/data/users/admin/ssl|directory|root|0|1001|770", "/usr/local/vesta/data/users/admin/ssl"},
		"a file where a folder should be":   {"/usr/local/vesta/data|directory|root|0|0|755", "/usr/local/vesta/data|regular file|root|0|0|644", "/usr/local/vesta/data"},
		"a folder where the file should be": {"example.com.key|regular file|root|0|0|660", "example.com.key|directory|root|0|0|700", "/usr/local/vesta/data/users/admin/ssl/example.com.key"},
		"a fifo where the file should be":   {"example.com.key|regular file|root|0|0|660", "example.com.key|fifo|root|0|0|600", "/usr/local/vesta/data/users/admin/ssl/example.com.key"},
	} {
		answer := strings.Replace(vestaPath, c.from, c.to, 1)
		if answer == vestaPath {
			t.Fatalf("%s: the fixture did not change", name)
		}
		var changeable *PathError
		if err := ParseTLSPath([]byte(answer), vestaKey); !errors.As(err, &changeable) || changeable.Folder != c.part {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, answer := range map[string]string{
		"no final newline":      strings.TrimSuffix(vestaPath, "\n"),
		"a part missing":        strings.Replace(vestaPath, "/usr/local/vesta/data|directory|root|0|0|755\n", "", 1),
		"a part too many":       vestaPath + "/usr/local/vesta/data/users/admin/ssl/example.com.key|regular file|root|0|0|660\n",
		"HestiaCP's way":        strings.ReplaceAll(vestaPath, "/usr/local/vesta", "/usr/local/hestia"),
		"another user's way":    strings.ReplaceAll(vestaPath, "/users/admin", "/users/other"),
		"another domain's file": strings.Replace(vestaPath, "ssl/example.com.key|", "ssl/other.example.com.key|", 1),
		"a field missing":       strings.Replace(vestaPath, "/usr|directory|root|0|0|755", "/usr|directory|root|0|755", 1),
		"root by another name":  strings.Replace(vestaPath, "/usr/local/vesta|directory|root|0|0|755", "/usr/local/vesta|directory|toor|0|0|755", 1),
		"a number with a sign":  strings.Replace(vestaPath, "/usr|directory|root|0|0|755", "/usr|directory|root|0|-0|755", 1),
		"a mode not in octal":   strings.Replace(vestaPath, "/usr|directory|root|0|0|755", "/usr|directory|root|0|0|8", 1),
		"an owner without name": strings.Replace(vestaPath, "/usr|directory|root|0|0|755", "/usr|directory|UNKNOWN|1234|0|755", 1),
	} {
		if err := ParseTLSPath([]byte(answer), vestaKey); !errors.Is(err, ErrServer) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An answer is judged for the file it was asked about only: VestaCP's
	// way is no answer for HestiaCP's file of the same user and domain,
	// nor for another of VestaCP's files.
	if err := ParseTLSPath([]byte(vestaPath), "/home/admin/conf/web/example.com/ssl/example.com.key"); !errors.Is(err, ErrServer) {
		t.Errorf("HestiaCP's file: %v", err)
	}
	if err := ParseTLSPath([]byte(hestiaPath), vestaKey); !errors.Is(err, ErrServer) {
		t.Errorf("HestiaCP's way for VestaCP's file: %v", err)
	}
	if err := ParseTLSPath([]byte(vestaPath), "/home/admin/conf/web/ssl.example.com.pem"); !errors.Is(err, ErrServer) {
		t.Errorf("another file's answer: %v", err)
	}
}
