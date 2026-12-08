package sitesource

import (
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The chain and CA lines Apache's main server sets, which a virtual host
// that sets none inherits (ApacheMain cites mod_ssl). The lists below are
// httpd -t -D DUMP_INCLUDES's output as Apache 2.4.58 printed it for the
// same files, the folder they stood in renamed /etc/httpd.

const (
	httpdConf  = "/etc/httpd/conf/httpd.conf"
	mainSite   = "/etc/httpd/conf.d/example.com.conf"
	mainLeaf   = "/etc/pki/tls/certs/example.com.crt"
	mainKey    = "/etc/pki/tls/private/example.com.key"
	interA     = "/etc/pki/tls/certs/intermediate-a.crt"
	interB     = "/etc/pki/tls/certs/intermediate-b.crt"
	caBundle   = "/etc/pki/tls/certs/intermediate-a-root.crt"
	mainCAPath = "/etc/pki/tls/certs/hashed"
)

// mainVhost is a virtual host whose certificate file holds the leaf
// alone, with lines of its own.
func mainVhost(lines string) string {
	return "<VirtualHost *:443>\nServerName example.com\nDocumentRoot /var/www/example.com\nSSLEngine on\nSSLCertificateFile " + mainLeaf + "\nSSLCertificateKeyFile " + mainKey + "\n" + lines + "</VirtualHost>\n"
}

// answerFor is FilesCommand's answer for files, as the command prints it.
func answerFor(inc *ApacheIncludes, files map[string]string) []byte {
	var b strings.Builder
	for _, f := range inc.readable() {
		if text, ok := files[f]; ok {
			b.WriteString("== " + f + "\n" + base64.StdEncoding.EncodeToString([]byte(text)) + "\n")
		}
	}
	return []byte(b.String())
}

// inherited reads the list and files as the move does, and gives the
// virtual hosts of the named files after Inherit.
func inherited(t *testing.T, list string, files map[string]string, vhosts ...string) []ApacheSite {
	t.Helper()
	inc, err := ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseApacheMain(inc, answerFor(inc, files))
	if err != nil {
		t.Fatal(err)
	}
	var sites []ApacheSite
	for _, f := range vhosts {
		s, err := ParseApache(f, []byte(files[f]))
		if err != nil {
			t.Fatal(err)
		}
		sites = append(sites, s...)
	}
	m.Inherit(sites)
	return sites
}

// mainCase lays out a main file whose line 1 is top's first line and
// whose Include of the site's file stands where top says {site}, and gives
// the site after Inherit.
func mainCase(t *testing.T, top, vhostLines string) ApacheSite {
	t.Helper()
	s := siteCase(t, top, mainVhost(vhostLines))
	if s.TLS == nil {
		t.Fatalf("site = %+v", s)
	}
	return s
}

// siteCase is mainCase for a virtual host written whole (vhost), which
// may name no certificate.
func siteCase(t *testing.T, top, vhost string) ApacheSite {
	t.Helper()
	before, _, ok := strings.Cut(top, "{site}")
	if !ok {
		t.Fatalf("no {site} in %q", top)
	}
	at := strings.Count(before, "\n") + 1
	list := "Included configuration files:\n  (*) " + httpdConf + "\n    (" + strconv.Itoa(at) + ") " + mainSite + "\n"
	files := map[string]string{httpdConf: strings.Replace(top, "{site}", "Include conf.d/example.com.conf", 1), mainSite: vhost}
	sites := inherited(t, list, files, mainSite)
	if len(sites) != 1 {
		t.Fatalf("sites = %+v", sites)
	}
	return sites[0]
}

// TestApacheMainChainIsInherited: each case is one Apache 2.4.58 was run
// with (ApacheMain): a virtual host without a chain line takes the main
// server's chain file or CA file, wherever the line stands and whatever
// the virtual host sets of the other; its own line wins; the last main
// line Apache read wins; and ChainFrom or CAFrom names the line.
func TestApacheMainChainIsInherited(t *testing.T) {
	at := func(n int) string { return httpdConf + " line " + strconv.Itoa(n) }
	for _, tc := range []struct {
		name, top, vhost string
		want             TLSFiles
	}{
		{"main chain file", "SSLCertificateChainFile " + interA + "\n{site}\n", "",
			TLSFiles{Chain: interA, ChainFrom: at(1)}},
		{"main CA file", "SSLCACertificateFile " + caBundle + "\n{site}\n", "",
			TLSFiles{CA: caBundle, CAFrom: at(1)}},
		{"own chain file over the main one", "SSLCertificateChainFile " + interB + "\n{site}\n", "SSLCertificateChainFile " + interA + "\n",
			TLSFiles{Chain: interA}},
		{"main chain file beside its own CA file", "SSLCertificateChainFile " + interA + "\n{site}\n", "SSLCACertificateFile " + caBundle + "\n",
			TLSFiles{Chain: interA, ChainFrom: at(1), CA: caBundle}},
		{"own chain file beside the main CA file", "SSLCACertificateFile " + caBundle + "\n{site}\n", "SSLCertificateChainFile " + interB + "\n",
			TLSFiles{Chain: interB, CA: caBundle, CAFrom: at(1)}},
		{"the last main line, after the virtual host", "SSLCertificateChainFile " + interB + "\n{site}\nSSLCertificateChainFile " + interA + "\n", "",
			TLSFiles{Chain: interA, ChainFrom: at(3)}},
		{"in IfModule ssl_module", "<IfModule ssl_module>\nSSLCertificateChainFile " + interA + "\n</IfModule>\n<IfModule !mod_ssl.c>\nSSLCertificateChainFile " + interB + "\n</IfModule>\n{site}\n", "",
			TLSFiles{Chain: interA, ChainFrom: at(2)}},
		{"in IfModule mod_ssl.c", "<IfModule mod_ssl.c>\n{site}\nSSLCertificateChainFile " + interA + "\n</IfModule>\n", "",
			TLSFiles{Chain: interA, ChainFrom: at(3)}},
		// Apache refuses a chain line in <Directory>; nothing in one is the
		// server's.
		{"in Directory", "<Directory /var/www>\nSSLCertificateChainFile " + interB + "\n</Directory>\n{site}\n", "",
			TLSFiles{}},
		{"none", "ServerRoot /etc/httpd\n{site}\n", "", TLSFiles{}},
	} {
		s := mainCase(t, tc.top, tc.vhost)
		want := tc.want
		want.Certificate, want.Key = mainLeaf, mainKey
		if *s.TLS != want || len(s.Notes) != 0 || len(s.Refused) != 0 {
			t.Errorf("%s: %+v, notes %s, refused %s", tc.name, *s.TLS, items(s.Notes), items(s.Refused))
		}
	}
}

// TestApacheMainLinesInConditionsAreNotes: a main line inside a condition
// Sifruno does not know is not taken; the plan names it, unless a line
// Apache read later replaced it anyway.
func TestApacheMainLinesInConditionsAreNotes(t *testing.T) {
	s := mainCase(t, "<IfDefine SSL>\nSSLCertificateChainFile "+interA+"\n</IfDefine>\n{site}\n", "")
	want := httpdConf + " line 2: SSLCertificateChainFile " + interA + ": Apache's main server sets this inside <IfDefine SSL> (" + httpdConf + " line 1), which Apache reads only when its condition holds, and whether it held on the old server is not known. It is not taken for the virtual host. If the certificate step then refuses the certificate as untrusted, put the chain after the certificate in its file on the old server."
	if s.TLS.Chain != "" || items(s.Notes) != want {
		t.Errorf("IfDefine: %+v\n%s", *s.TLS, items(s.Notes))
	}
	s = mainCase(t, "SSLCertificateChainFile "+interB+"\n<IfModule mod_headers.c>\nSSLCertificateChainFile "+interA+"\n</IfModule>\n{site}\n", "")
	if s.TLS.Chain != interB || len(s.Notes) != 1 || !strings.Contains(s.Notes[0].Text, "inside <IfModule mod_headers.c> ("+httpdConf+" line 2), which Apache reads only when that module is loaded") {
		t.Errorf("IfModule after a line: %+v\n%s", *s.TLS, items(s.Notes))
	}
	// A later line replaces whatever the condition set.
	s = mainCase(t, "<IfVersion >= 2.4>\nSSLCertificateChainFile "+interB+"\n</IfVersion>\nSSLCertificateChainFile "+interA+"\n{site}\n", "")
	if s.TLS.Chain != interA || len(s.Notes) != 0 {
		t.Errorf("a line after the condition: %+v\n%s", *s.TLS, items(s.Notes))
	}
	// Apache matches a module's name exactly, so this section was not
	// read; Sifruno does not take it either, and says why.
	s = mainCase(t, "<IfModule MOD_SSL.C>\nSSLCACertificateFile "+caBundle+"\n</IfModule>\n{site}\n", "")
	if s.TLS.CA != "" || len(s.Notes) != 1 {
		t.Errorf("IfModule MOD_SSL.C: %+v\n%s", *s.TLS, items(s.Notes))
	}
	// With its own chain file, a CA file in doubt changes nothing.
	s = mainCase(t, "<IfDefine SSL>\nSSLCACertificateFile "+caBundle+"\n</IfDefine>\n{site}\n", "SSLCertificateChainFile "+interA+"\n")
	if len(s.Notes) != 0 {
		t.Errorf("CA file in doubt beside a chain file: %s", items(s.Notes))
	}
}

// TestApacheMainCAFolder: a CA folder the virtual host inherits is a note,
// as its own is; a chain file it inherits takes its own folder's note away.
func TestApacheMainCAFolder(t *testing.T) {
	s := mainCase(t, "SSLCACertificatePath "+mainCAPath+"\n{site}\n", "")
	want := httpdConf + " line 1: SSLCACertificatePath " + mainCAPath + ", which the virtual host inherits from Apache's main server: " + caPathNote
	if *s.TLS != (TLSFiles{Certificate: mainLeaf, Key: mainKey}) || items(s.Notes) != want {
		t.Errorf("inherited folder: %+v\n%s", *s.TLS, items(s.Notes))
	}
	s = mainCase(t, "SSLCertificateChainFile "+interA+"\n{site}\n", "SSLCACertificatePath "+mainCAPath+"\n")
	if s.TLS.Chain != interA || len(s.Notes) != 0 {
		t.Errorf("own folder beside an inherited chain file: %+v\n%s", *s.TLS, items(s.Notes))
	}
	s = mainCase(t, "SSLCACertificatePath /etc/ssl/certs\n{site}\n", "SSLCACertificatePath "+mainCAPath+"\n")
	if len(s.Notes) != 1 || !strings.HasPrefix(s.Notes[0].Text, "SSLCACertificatePath "+mainCAPath+": ") {
		t.Errorf("own folder over the main one: %s", items(s.Notes))
	}
	// A folder a file the virtual host includes sets after its own line
	// holds instead of its own.
	const inc = "/etc/httpd/conf.d/example.com-ca.inc"
	list := "  (*) " + httpdConf + "\n    (1) " + mainSite + "\n      (8) " + inc + "\n"
	files := map[string]string{
		httpdConf: "Include conf.d/example.com.conf\n",
		mainSite:  mainVhost("SSLCACertificatePath /etc/ssl/certs\nInclude conf.d/example.com-ca.inc\n"),
		inc:       "SSLCACertificatePath " + mainCAPath + "\n",
	}
	s = inherited(t, list, files, mainSite)[0]
	want = inc + " line 1: SSLCACertificatePath " + mainCAPath + ", in a file the virtual host includes: " + caPathNote
	if items(s.Notes) != want {
		t.Errorf("included folder over its own:\n%s", items(s.Notes))
	}
}

// liveGlobList is what Apache 2.4.58 listed for a main file whose line 14
// is "Include conf.d/*.conf", line 15 "Include d" (a folder), line 17
// "Include never.conf" inside <IfModule !mod_ssl.c> and line 19
// "Include conf.d/30-three.conf", where 10-one.conf's line 4 is
// "IncludeOptional nothing/*.conf", which names no file: the second and
// third files of the pattern carry that line 4, and the folder's files
// come in name order, a folder's own folder's after them.
const liveGlobList = `Included configuration files:
  (*) /etc/httpd/conf/httpd.conf
    (14) /etc/httpd/conf.d/10-one.conf
    (4) /etc/httpd/conf.d/20-two.conf
    (4) /etc/httpd/conf.d/30-three.conf
    (15) /etc/httpd/d/a.conf
    (15) /etc/httpd/d/c.txt
    (15) /etc/httpd/d/sub/b.conf
    (19) /etc/httpd/conf.d/30-three.conf
`

// TestApacheIncludesListIsATree reads the list as Apache printed it.
func TestApacheIncludesListIsATree(t *testing.T) {
	inc, err := ParseApacheIncludes([]byte(liveGlobList))
	if err != nil || len(inc.roots) != 1 || inc.clipped {
		t.Fatalf("%v %+v", err, inc)
	}
	var got []string
	for _, c := range inc.roots[0].children {
		got = append(got, strconv.Itoa(c.line)+" "+c.file)
	}
	want := []string{"14 /etc/httpd/conf.d/10-one.conf", "4 /etc/httpd/conf.d/20-two.conf", "4 /etc/httpd/conf.d/30-three.conf", "15 /etc/httpd/d/a.conf", "15 /etc/httpd/d/c.txt", "15 /etc/httpd/d/sub/b.conf", "19 /etc/httpd/conf.d/30-three.conf"}
	if !slices.Equal(got, want) {
		t.Fatalf("children %q", got)
	}
	if files := inc.readable(); len(files) != 7 || files[0] != httpdConf || files[6] != "/etc/httpd/d/sub/b.conf" {
		t.Fatalf("files %q", files)
	}
	nested := "Included configuration files:\n  (*) /etc/apache2/apache2.conf\n    (146) /etc/apache2/mods-enabled/a.load\n      (2) /etc/apache2/sub/x.conf\n    (225) /etc/apache2/ports.conf\n"
	if inc, err := ParseApacheIncludes([]byte(nested)); err != nil || len(inc.roots[0].children) != 2 || len(inc.roots[0].children[0].children) != 1 {
		t.Fatalf("nested: %v %+v", err, inc)
	}
	// No Apache, or one older than 2.4.23: no list.
	if inc, err := ParseApacheIncludes(nil); err != nil || len(inc.roots) != 0 {
		t.Fatalf("empty: %v %+v", err, inc)
	}
	for _, bad := range []string{
		"  (*) /etc/httpd/conf/httpd.conf\n        (2) /etc/httpd/conf.d/a.conf\n",
		"    (2) /etc/httpd/conf.d/a.conf\n",
		"  (2) /etc/httpd/conf.d/a.conf\n",
		"    (*) /etc/httpd/conf/httpd.conf\n",
		"  (*) /etc/httpd/conf/\xff.conf\n",
	} {
		if _, err := ParseApacheIncludes([]byte(bad)); !errors.Is(err, ErrServer) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	var long strings.Builder
	long.WriteString("  (*) " + httpdConf + "\n")
	for range maxApacheIncludes {
		long.WriteString("    (1) /etc/httpd/conf.d/a.conf\n")
	}
	if inc, err := ParseApacheIncludes([]byte(long.String())); err != nil || !inc.clipped || len(inc.roots[0].children) != maxApacheIncludes-1 {
		t.Fatalf("long: %v", err)
	}
}

// TestApacheMainPlacesEachIncludedFile: with liveGlobList's files, the
// chain line in the second file of the pattern counts at line 14, not at
// line 4, and the line of the folder's file at line 15; the file included
// again at line 19 sets nothing. The last line Apache read is 20-two.conf's.
func TestApacheMainPlacesEachIncludedFile(t *testing.T) {
	top := strings.Repeat("ServerRoot /etc/httpd\n", 13) + "Include conf.d/*.conf\nInclude d\n<IfModule !mod_ssl.c>\nInclude never.conf\n</IfModule>\nInclude conf.d/30-three.conf\n"
	files := map[string]string{
		httpdConf:                         top,
		"/etc/httpd/conf.d/10-one.conf":   "SSLCertificateChainFile " + interB + "\n\n\nIncludeOptional nothing/*.conf\n" + mainVhost(""),
		"/etc/httpd/conf.d/20-two.conf":   "SSLCertificateChainFile " + interA + "\n",
		"/etc/httpd/conf.d/30-three.conf": "# nothing\n",
		"/etc/httpd/d/a.conf":             "SSLCACertificateFile " + caBundle + "\n",
		"/etc/httpd/d/c.txt":              "\n",
		"/etc/httpd/d/sub/b.conf":         "\n",
	}
	sites := inherited(t, liveGlobList, files, "/etc/httpd/conf.d/10-one.conf")
	if len(sites) != 1 {
		t.Fatalf("sites = %+v", sites)
	}
	want := TLSFiles{Certificate: mainLeaf, Key: mainKey, Chain: interA, ChainFrom: "/etc/httpd/conf.d/20-two.conf line 1", CA: caBundle, CAFrom: "/etc/httpd/d/a.conf line 1"}
	if s := sites[0]; *s.TLS != want || len(s.Notes) != 0 {
		t.Fatalf("%+v\nnotes %s", *s.TLS, items(s.Notes))
	}
}

// TestApacheMainIncludeContinued: Apache gives an Include continued over
// two lines its last line (15 for one from 14 to 15, as 2.4.58 listed it).
func TestApacheMainIncludeContinued(t *testing.T) {
	list := "  (*) " + httpdConf + "\n    (3) " + mainSite + "\n"
	files := map[string]string{httpdConf: "SSLCertificateChainFile " + interA + "\nInclude \\\n  conf.d/example.com.conf\n", mainSite: mainVhost("")}
	if s := inherited(t, list, files, mainSite); s[0].TLS.Chain != interA || len(s[0].Notes) != 0 {
		t.Fatalf("%+v %s", *s[0].TLS, items(s[0].Notes))
	}
}

// TestApacheVhostIncludedChain: a chain line in a file the virtual host
// includes is the virtual host's, read where the Include stands: after
// its own line it wins, and the site takes it with the line named.
func TestApacheVhostIncludedChain(t *testing.T) {
	const inc = "/etc/httpd/conf.d/example.com-chain.inc"
	list := "  (*) " + httpdConf + "\n    (2) " + mainSite + "\n      (7) " + inc + "\n"
	files := map[string]string{
		httpdConf: "SSLCertificateChainFile " + interB + "\nInclude conf.d/example.com.conf\n",
		mainSite:  mainVhost("IncludeOptional conf.d/example.com-chain.inc\n"),
		inc:       "\nSSLCertificateChainFile " + interA + "\n",
	}
	s := inherited(t, list, files, mainSite)[0]
	if s.TLS.Chain != interA || s.TLS.ChainFrom != inc+" line 2" || len(s.Notes) != 0 {
		t.Fatalf("%+v %s", *s.TLS, items(s.Notes))
	}
	// Its own line after the Include wins over the included file's.
	files[mainSite] = mainVhost("IncludeOptional conf.d/example.com-chain.inc\nSSLCertificateChainFile /etc/pki/tls/certs/own.crt\n")
	s = inherited(t, list, files, mainSite)[0]
	if s.TLS.Chain != "/etc/pki/tls/certs/own.crt" || s.TLS.ChainFrom != "" {
		t.Fatalf("own line last: %+v", *s.TLS)
	}
}

// TestApacheMainFilesNotRead: a file Apache reads that Sifruno does not
// read (outside the configuration folders, or not in the answer) may set
// the chain, so a site that would inherit it is told, naming the line that
// includes it; one the virtual host includes is the virtual host's doubt.
func TestApacheMainFilesNotRead(t *testing.T) {
	const custom = "/opt/custom/ssl-chain.conf"
	const userFile = "/home/admin/conf/web/example.com/apache2.ssl.conf_custom"
	list := "  (*) " + httpdConf + "\n    (2) " + custom + "\n    (3) " + mainSite + "\n      (7) " + userFile + "\n"
	files := map[string]string{
		httpdConf: "SSLCertificateChainFile " + interA + "\nInclude /opt/custom/ssl-chain.conf\nInclude conf.d/example.com.conf\n",
		mainSite:  mainVhost("IncludeOptional " + userFile + "\n"),
	}
	s := inherited(t, list, files, mainSite)[0]
	want := []string{
		mainSite + " line 7: The virtual host includes " + userFile + ", and Sifruno did not read it: it is outside the folders Sifruno reads Apache's configuration from (/etc/httpd, /etc/apache2, /usr/local/apache/conf and DirectAdmin's users' folders). A certificate, key, chain or CA file it may name for the virtual host is not known." + untrustedNote,
		httpdConf + " line 2: Apache reads " + custom + " outside its virtual hosts, and Sifruno did not read it: it is outside the folders Sifruno reads Apache's configuration from (/etc/httpd, /etc/apache2, /usr/local/apache/conf and DirectAdmin's users' folders). A certificate, key, chain or CA file it may set for every virtual host is not known." + untrustedNote,
	}
	if s.TLS.Chain != interA || items(s.Notes) != strings.Join(want, "\n") {
		t.Fatalf("%+v\n%s", *s.TLS, items(s.Notes))
	}
	// Without the files' answer nothing is read, the main file included.
	inc, err := ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseApacheMain(inc, nil)
	if err != nil {
		t.Fatal(err)
	}
	sites, _ := ParseApache(mainSite, []byte(files[mainSite]))
	m.Inherit(sites)
	if sites[0].TLS.Chain != "" || !strings.Contains(items(sites[0].Notes), httpdConf+": Apache reads "+httpdConf+" outside its virtual hosts, and Sifruno did not read it: the old server's answer does not hold it.") {
		t.Fatalf("no answer: %+v\n%s", *sites[0].TLS, items(sites[0].Notes))
	}
}

// TestApacheMainNotListed: an Apache that lists no files (older than
// 2.4.23) leaves the main server's lines unknown, which matters to a site
// without a chain file of its own only. A site without a certificate gets
// nothing, and a nil ApacheMain changes nothing.
func TestApacheMainNotListed(t *testing.T) {
	m, err := ParseApacheMain(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sites, err := ParseApache(mainSite, []byte(mainVhost("")+mainVhost("SSLCertificateChainFile "+interA+"\n")+"<VirtualHost *:80>\nServerName example.com\nDocumentRoot /var/www/example.com\n</VirtualHost>\n"))
	if err != nil || len(sites) != 3 {
		t.Fatal(err)
	}
	m.Inherit(sites)
	want := mainSite + " line 1: Apache did not list the files it reads (httpd -t -D DUMP_INCLUDES, from Apache 2.4.23), so a certificate chain or CA file set outside the virtual host, which it would inherit, is not known." + untrustedNote
	if items(sites[0].Notes) != want || len(sites[1].Notes) != 0 || len(sites[2].Notes) != 0 || sites[2].TLS != nil {
		t.Fatalf("notes:\n%s\n%s\n%s", items(sites[0].Notes), items(sites[1].Notes), items(sites[2].Notes))
	}
	var none *ApacheMain
	none.Inherit(sites)
}

// TestApacheMainFilesCommand: the command reads each file of the list
// once that ConfigFileCommand would read, and the answer, from a POSIX
// shell on files laid out below a temporary root, reads back.
func TestApacheMainFilesCommand(t *testing.T) {
	list := "  (*) " + httpdConf + "\n    (1) /etc/httpd/conf.d/a.conf\n    (2) /etc/httpd/conf.d/a.conf\n    (3) /etc/letsencrypt/options-ssl-apache.conf\n    (4) /etc/httpd/conf.d/with space.conf\n    (5) /etc/httpd/conf.d/gone.conf\n    (6) " + mainSite + "\n"
	inc, err := ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	command, ok := inc.FilesCommand()
	want := `for f in /etc/httpd/conf/httpd.conf /etc/httpd/conf.d/a.conf /etc/httpd/conf.d/gone.conf /etc/httpd/conf.d/example.com.conf; do [ -f "$f" ] || continue; printf '== %s\n' "$f"; /usr/bin/head -c 1048577 -- "$f" | /usr/bin/base64 -w 0; printf '\n'; done; exit 0`
	if !ok || command != want {
		t.Fatalf("command %q", command)
	}
	if _, ok := (&ApacheIncludes{roots: []*apacheInclude{{file: "/opt/x.conf"}}}).FilesCommand(); ok {
		t.Fatal("a list with no file in the folders gives a command")
	}
	for _, p := range []string{"/usr/bin/head", "/usr/bin/base64"} {
		if _, err := os.Stat(p); err != nil {
			t.Skip("no " + p)
		}
	}
	root := t.TempDir()
	files := map[string]string{
		httpdConf:                  "Include conf.d/a.conf\nInclude conf.d/a.conf\nInclude /etc/letsencrypt/options-ssl-apache.conf\nInclude \"conf.d/with space.conf\"\nIncludeOptional conf.d/gone.conf\nInclude conf.d/example.com.conf\n",
		"/etc/httpd/conf.d/a.conf": "SSLCertificateChainFile " + interA + "\n",
		mainSite:                   mainVhost(""),
	}
	for name, text := range files {
		at := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command("/bin/sh", "-c", below(t, command, root)).Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	m, err := ParseApacheMain(inc, []byte(strings.ReplaceAll(string(out), root, "")))
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	sites, _ := ParseApache(mainSite, []byte(files[mainSite]))
	m.Inherit(sites)
	notes := items(sites[0].Notes)
	if sites[0].TLS.Chain != interA || sites[0].TLS.ChainFrom != "/etc/httpd/conf.d/a.conf line 1" ||
		!strings.Contains(notes, "Apache reads /etc/letsencrypt/options-ssl-apache.conf outside its virtual hosts") ||
		!strings.Contains(notes, "Apache reads /etc/httpd/conf.d/with space.conf outside its virtual hosts, and Sifruno did not read it: its name holds characters") ||
		!strings.Contains(notes, "Apache reads /etc/httpd/conf.d/gone.conf outside its virtual hosts, and Sifruno did not read it: the old server's answer does not hold it") {
		t.Fatalf("%+v\n%s", *sites[0].TLS, notes)
	}
}

// TestApacheMainAnswerIsStrict: an answer naming a file the command did
// not read, naming one twice, or with a line that is not base64 is not the
// command's.
func TestApacheMainAnswerIsStrict(t *testing.T) {
	inc, err := ParseApacheIncludes([]byte("  (*) " + httpdConf + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"== /etc/shadow\nAAAA\n", "== " + httpdConf + "\nAAAA\n== " + httpdConf + "\nAAAA\n", "== " + httpdConf + "\nnot base64!\n", "garbage\n", "== " + httpdConf} {
		if _, err := ParseApacheMain(inc, []byte(bad)); !errors.Is(err, ErrServer) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := ParseApacheMain(inc, []byte("== "+httpdConf+"\n\n")); err != nil {
		t.Errorf("an empty file: %v", err)
	}
}

func TestIncludeNames(t *testing.T) {
	for _, tc := range []struct {
		pattern, file string
		want          bool
	}{
		{"conf.d/*.conf", "/etc/httpd/conf.d/a.conf", true},
		{"conf.d/*.conf", "/etc/httpd/d/a.conf", false},
		{"/etc/httpd/conf.d/*.conf", "/etc/httpd/conf.d/a.conf", true},
		{"/etc/httpd/conf.d/*.conf", "/etc/apache2/conf.d/a.conf", false},
		{"d", "/etc/httpd/d/sub/b.conf", true},
		{"/etc/httpd/d/", "/etc/httpd/d/sub/b.conf", true},
		{"sites-enabled/*", "/etc/apache2/sites-enabled/sub/x.conf", true},
		{"/etc/httpd/*/vhosts/*.conf", "/etc/httpd/plesk.conf.d/vhosts/example.com.conf", true},
		{"conf.d/30-three.conf", "/etc/httpd/conf.d/20-two.conf", false},
		{"", "/etc/httpd/conf.d/a.conf", false},
	} {
		if got := includeNames(tc.pattern, tc.file); got != tc.want {
			t.Errorf("includeNames(%q, %q) = %t", tc.pattern, tc.file, got)
		}
	}
}

// The certificate and key a virtual host that turns TLS on and names none
// takes from the main server, and the paths mod_ssl reads below
// ServerRoot (ApacheMain cites mod_ssl and core).

const (
	mainCert    = "/etc/pki/tls/certs/localhost.crt"
	mainCertKey = "/etc/pki/tls/private/localhost.key"
	mainEC      = "/etc/pki/tls/certs/localhost-ec.crt"
	mainECKey   = "/etc/pki/tls/private/localhost-ec.key"
)

// bareVhost is a virtual host on port with the lines given (from its line
// 4) and no certificate line of its own.
func bareVhost(port, lines string) string {
	return "<VirtualHost *:" + port + ">\nServerName example.com\nDocumentRoot /var/www/example.com\n" + lines + "</VirtualHost>\n"
}

// TestMergeCertKeys: mod_ssl's merge of the certificate or key lists puts
// the virtual host's lines in the main server's places, up to three, then
// the main server's past them, then the virtual host's past three.
func TestMergeCertKeys(t *testing.T) {
	lines := func(prefix string, n int) []apacheCertLine {
		var out []apacheCertLine
		for i := range n {
			out = append(out, apacheCertLine{value: prefix + strconv.Itoa(i)})
		}
		return out
	}
	for _, tc := range []struct {
		main, vhost int
		want        string
	}{
		{4, 0, "M0 M1 M2 M3"},
		{2, 1, "V0 M1"},
		{1, 2, "V0 V1"},
		{0, 0, ""},
		{5, 4, "V0 V1 V2 M3 M4 V3"},
	} {
		var got []string
		for _, l := range mergeCertKeys(lines("M", tc.main), lines("V", tc.vhost)) {
			got = append(got, l.value)
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("main %d, vhost %d: %q", tc.main, tc.vhost, got)
		}
	}
}

// TestApacheMainCertificateIsInherited: a virtual host that turns TLS on,
// itself or through the main server's SSLEngine, and names no certificate
// takes the main server's last certificate with the key in the same place,
// or that file for its key, wherever the main lines stand; a note names
// them. Its own certificate wins; one that turns TLS off or sets no
// SSLEngine gets none.
func TestApacheMainCertificateIsInherited(t *testing.T) {
	const site = mainSite + " line "
	const conf = httpdConf + " line "
	both := "SSLCertificateFile " + mainCert + "\nSSLCertificateKeyFile " + mainCertKey + "\n"
	for _, tc := range []struct {
		name, top, vhost string
		want             *TLSFiles
		notes            []string
	}{
		{"SSLEngine on", both + "{site}\n", bareVhost("443", "SSLEngine on\n"), &TLSFiles{Certificate: mainCert, Key: mainCertKey},
			[]string{conf + "1: The virtual host turns TLS on (SSLEngine on, " + site + "4) and names no certificate of its own. Apache served it the certificate in the main server's SSLCertificateFile " + mainCert + " (" + conf + "1), with the key from the main server's SSLCertificateKeyFile " + mainCertKey + " (" + conf + "2). The move copies that certificate."}},
		{"SSLEngine Optional", both + "{site}\n", bareVhost("443", "SSLEngine Optional\n"), &TLSFiles{Certificate: mainCert, Key: mainCertKey},
			[]string{"(SSLEngine Optional, " + site + "4)"}},
		{"key in the certificate file", "SSLCertificateFile " + mainCert + "\n{site}\n", bareVhost("443", "SSLEngine on\n"), &TLSFiles{Certificate: mainCert, Key: mainCert},
			[]string{"with the key from that same file, as no SSLCertificateKeyFile stands in its place."}},
		{"main lines after the virtual host", "{site}\n" + both, bareVhost("443", "SSLEngine on\n"), &TLSFiles{Certificate: mainCert, Key: mainCertKey},
			[]string{"(" + conf + "2), with the key from the main server's SSLCertificateKeyFile " + mainCertKey + " (" + conf + "3)"}},
		{"the last main certificate", "SSLCertificateFile " + mainLeaf + "\nSSLCertificateFile " + mainCert + "\n{site}\n", bareVhost("443", "SSLEngine on\n"), &TLSFiles{Certificate: mainCert, Key: mainCert},
			[]string{"SSLCertificateFile " + mainCert + " (" + conf + "2)", conf + "1: Apache also loads the main server's SSLCertificateFile " + mainLeaf + " for this virtual host, as mod_ssl keeps the main server's certificate lines past the virtual host's own. A visitor gets the last certificate Apache loaded of the kind of key the visitor's browser takes (RSA or ECDSA), which may be that one; the move copies " + mainCert + " only."}},
		// Keys pair by place: the second certificate has no key line in its
		// place, so its key is in its own file.
		{"two kinds of key", both + "SSLCertificateFile " + mainEC + "\n{site}\n", bareVhost("443", "SSLEngine on\n"), &TLSFiles{Certificate: mainEC, Key: mainEC},
			[]string{"SSLCertificateFile " + mainEC + " (" + conf + "3), with the key from that same file", "Apache also loads the main server's SSLCertificateFile " + mainCert}},
		{"the main server's SSLEngine", "SSLEngine on\n" + both + "{site}\n", bareVhost("443", ""), &TLSFiles{Certificate: mainCert, Key: mainCertKey},
			[]string{conf + "2: Apache's main server turns TLS on for the virtual host, which does not set SSLEngine itself (SSLEngine on, " + conf + "1), and the virtual host names no certificate of its own. Apache served it"}},
		{"its own SSLEngine off over the main server's on", "SSLEngine on\n" + both + "{site}\n", bareVhost("443", "SSLEngine off\n"), nil, nil},
		{"SSLEngine off", both + "{site}\n", bareVhost("443", "SSLEngine off\n"), nil, nil},
		{"no SSLEngine on port 80", "Listen 80\nListen 443\n" + both + "{site}\n", bareVhost("80", ""), nil, nil},
		{"no SSLEngine and no https port", both + "{site}\n", bareVhost("443", ""), nil, nil},
		{"no SSLEngine on port 443", "<IfModule ssl_module>\nListen 443\n</IfModule>\n" + both + "{site}\n", bareVhost("443", ""), nil,
			[]string{site + "1: The virtual host sets no SSLEngine, and mod_ssl turns TLS on for such a virtual host when its address takes the https protocol of a Listen line (one for port 443, or one ending in https, with the same address and port) and a certificate holds for it, here the main server's SSLCertificateFile " + mainCert + " (" + conf + "4). Whether its address took that protocol is not known, so the certificate is not taken." + certNote}},
		{"no SSLEngine on a port Listen makes https", "Listen 127.0.0.1:8443 https\n" + both + "{site}\n", bareVhost("8443", ""), nil, []string{"The virtual host sets no SSLEngine"}},
		{"no SSLEngine on a port Listen makes http", "Listen 8443\n" + both + "{site}\n", bareVhost("8443", ""), nil, nil},
		{"its own certificate", both + "{site}\n", mainVhost(""), &TLSFiles{Certificate: mainLeaf, Key: mainKey}, nil},
		// Its own certificate takes the main server's first place; the
		// main server's second follows it.
		{"its own certificate and the main server's second", both + "SSLCertificateFile " + mainEC + "\nSSLCertificateKeyFile " + mainECKey + "\n{site}\n", mainVhost(""), &TLSFiles{Certificate: mainLeaf, Key: mainKey},
			[]string{conf + "3: Apache also loads the main server's SSLCertificateFile " + mainEC + " for this virtual host"}},
		{"its own certificate and the main server's key", "SSLCertificateKeyFile " + mainCertKey + "\n{site}\n", bareVhost("443", "SSLEngine on\nSSLCertificateFile "+mainLeaf+"\n"), &TLSFiles{Certificate: mainLeaf, Key: mainCertKey},
			[]string{conf + "1: Apache read the key of the virtual host's certificate " + mainLeaf + " from the main server's SSLCertificateKeyFile " + mainCertKey + " (" + conf + "1): mod_ssl pairs each SSLCertificateFile line with the SSLCertificateKeyFile line in the same place of the list it merges from the virtual host's lines and the main server's. The move reads the key from there."}},
		{"its own key line alone", "SSLCertificateFile " + mainCert + "\n{site}\n", bareVhost("443", "SSLEngine on\nSSLCertificateKeyFile "+mainKey+"\n"), &TLSFiles{Certificate: mainCert, Key: mainKey},
			[]string{"Apache served it the certificate in the main server's SSLCertificateFile " + mainCert + " (" + conf + "1), with the key from SSLCertificateKeyFile " + mainKey + " (" + site + "5)."}},
		{"no certificate anywhere", "{site}\n", bareVhost("443", "SSLEngine on\n"), nil,
			[]string{site + "1: The virtual host turns TLS on (SSLEngine on, " + site + "4) and no SSLCertificateFile holds for it, so Apache served it a certificate a module gave it (mod_md's, for one), or none. That certificate is not copied."}},
	} {
		s := siteCase(t, tc.top, tc.vhost)
		notes := items(s.Notes)
		switch {
		case tc.want == nil && s.TLS != nil, tc.want != nil && (s.TLS == nil || *s.TLS != *tc.want):
			t.Errorf("%s: TLS %+v", tc.name, s.TLS)
		case len(s.Notes) != len(tc.notes) || len(s.Refused) != 0:
			t.Errorf("%s: notes\n%s\nrefused %s", tc.name, notes, items(s.Refused))
		}
		for _, want := range tc.notes {
			if !strings.Contains(notes, want) {
				t.Errorf("%s: no note %q in\n%s", tc.name, want, notes)
			}
		}
	}
}

// TestApacheMainCertificateIncluded: a certificate line in a file the
// virtual host includes is the virtual host's; read after its own line,
// it wins, and a note names it.
func TestApacheMainCertificateIncluded(t *testing.T) {
	const inc = "/etc/httpd/conf.d/example.com-cert.inc"
	list := "  (*) " + httpdConf + "\n    (2) " + mainSite + "\n      (5) " + inc + "\n"
	files := map[string]string{
		httpdConf: "SSLCertificateFile " + mainCert + "\nInclude conf.d/example.com.conf\n",
		mainSite:  bareVhost("443", "SSLEngine on\nInclude conf.d/example.com-cert.inc\n"),
		inc:       "SSLCertificateFile " + mainLeaf + "\nSSLCertificateKeyFile " + mainKey + "\n",
	}
	s := inherited(t, list, files, mainSite)[0]
	want := inc + " line 1: The virtual host turns TLS on (SSLEngine on, " + mainSite + " line 4). Apache served it the certificate in SSLCertificateFile " + mainLeaf + ", in a file the virtual host includes (" + inc + " line 1), with the key from SSLCertificateKeyFile " + mainKey + ", in a file the virtual host includes (" + inc + " line 2). The move copies that certificate."
	if s.TLS == nil || *s.TLS != (TLSFiles{Certificate: mainLeaf, Key: mainKey}) || items(s.Notes) != want {
		t.Fatalf("%+v\n%s", s.TLS, items(s.Notes))
	}
}

// TestApacheMainCertificateInConditionIsANote: a main server's
// certificate, key or SSLEngine line in a condition Sifruno does not know
// is not taken, and a note names it where it may count.
func TestApacheMainCertificateInConditionIsANote(t *testing.T) {
	const conf = httpdConf + " line "
	s := siteCase(t, "<IfDefine SSL>\nSSLCertificateFile "+mainCert+"\n</IfDefine>\n{site}\n", bareVhost("443", "SSLEngine on\n"))
	want := conf + "2: SSLCertificateFile " + mainCert + ": Apache's main server sets this inside <IfDefine SSL> (" + conf + "1), which Apache reads only when its condition holds, and whether it held on the old server is not known. It is not taken for the virtual host." + certNote
	if s.TLS != nil || items(s.Notes) != want {
		t.Errorf("certificate in IfDefine: %+v\n%s", s.TLS, items(s.Notes))
	}
	// The certificate is taken; the key line in doubt is a note.
	s = siteCase(t, "SSLCertificateFile "+mainCert+"\n<IfModule mod_headers.c>\nSSLCertificateKeyFile "+mainCertKey+"\n</IfModule>\n{site}\n", bareVhost("443", "SSLEngine on\n"))
	if s.TLS == nil || *s.TLS != (TLSFiles{Certificate: mainCert, Key: mainCert}) || len(s.Notes) != 2 || !strings.Contains(s.Notes[1].Text, "SSLCertificateKeyFile "+mainCertKey+": Apache's main server sets this inside <IfModule mod_headers.c>") {
		t.Errorf("key in IfModule: %+v\n%s", s.TLS, items(s.Notes))
	}
	// An SSLEngine in doubt matters to a virtual host that sets none.
	s = siteCase(t, "<IfDefine SSL>\nSSLEngine on\n</IfDefine>\nSSLCertificateFile "+mainCert+"\n{site}\n", bareVhost("443", ""))
	if s.TLS != nil || len(s.Notes) != 1 || !strings.HasPrefix(s.Notes[0].Text, "SSLEngine on: Apache's main server sets this inside <IfDefine SSL>") {
		t.Errorf("SSLEngine in IfDefine: %+v\n%s", s.TLS, items(s.Notes))
	}
	s = siteCase(t, "<IfDefine SSL>\nSSLEngine on\n</IfDefine>\nSSLCertificateFile "+mainCert+"\n{site}\n", bareVhost("443", "SSLEngine off\n"))
	if s.TLS != nil || len(s.Notes) != 0 {
		t.Errorf("SSLEngine in IfDefine, off in the virtual host: %+v\n%s", s.TLS, items(s.Notes))
	}
	// A file not read may set the certificate of a virtual host that
	// turns TLS on and gets none.
	list := "  (*) " + httpdConf + "\n    (1) /opt/custom/ssl.conf\n    (2) " + mainSite + "\n"
	files := map[string]string{httpdConf: "Include /opt/custom/ssl.conf\nInclude conf.d/example.com.conf\n", mainSite: bareVhost("443", "SSLEngine on\n")}
	s = inherited(t, list, files, mainSite)[0]
	if s.TLS != nil || len(s.Notes) != 1 || !strings.HasPrefix(s.Notes[0].Text, "Apache reads /opt/custom/ssl.conf outside its virtual hosts, and Sifruno did not read it") {
		t.Errorf("file not read: %+v\n%s", s.TLS, items(s.Notes))
	}
}

// TestApacheMainRelativePaths: a relative certificate, key, chain or CA
// path, the virtual host's own or the main server's, is read below the
// last ServerRoot Apache read, also one read after the line; without one
// it stays as written, with a note.
func TestApacheMainRelativePaths(t *testing.T) {
	own := "SSLCertificateFile conf/ssl.crt/server.crt\nSSLCertificateKeyFile conf/ssl.key/server.key\nSSLCertificateChainFile conf/ssl.crt/chain.crt\nSSLCACertificateFile ../pki/tls/certs/ca.crt\n"
	resolved := TLSFiles{Certificate: "/etc/httpd/conf/ssl.crt/server.crt", Key: "/etc/httpd/conf/ssl.key/server.key", Chain: "/etc/httpd/conf/ssl.crt/chain.crt", CA: "/etc/pki/tls/certs/ca.crt"}
	for name, top := range map[string]string{
		"ServerRoot before":           "ServerRoot /etc/httpd\n{site}\n",
		"ServerRoot after":            "{site}\nServerRoot \"/etc/httpd/\"\n",
		"the last ServerRoot":         "ServerRoot /opt/old\n{site}\nServerRoot /etc/httpd\n",
		"ServerRoot in ssl_module":    "<IfModule ssl_module>\nServerRoot /etc/httpd\n</IfModule>\n{site}\n",
		"ServerRoot in a Directory":   "ServerRoot /etc/httpd\n<Directory />\nServerRoot /opt/old\n</Directory>\n{site}\n",
		"ServerRoot in a VirtualHost": "ServerRoot /etc/httpd\n<VirtualHost *:80>\nServerRoot /opt/old\n</VirtualHost>\n{site}\n",
	} {
		s := siteCase(t, top, bareVhost("443", "SSLEngine on\n"+own))
		if s.TLS == nil || *s.TLS != resolved || len(s.Notes) != 0 {
			t.Errorf("%s: %+v\n%s", name, s.TLS, items(s.Notes))
		}
	}
	// The main server's lines, taken for the virtual host.
	s := siteCase(t, "ServerRoot /etc/httpd\nSSLCertificateFile conf/ssl.crt/server.crt\nSSLCertificateChainFile conf/ssl.crt/chain.crt\nSSLCACertificateFile conf/ssl.crt/ca.crt\n{site}\n", bareVhost("443", "SSLEngine on\n"))
	want := TLSFiles{Certificate: "/etc/httpd/conf/ssl.crt/server.crt", Key: "/etc/httpd/conf/ssl.crt/server.crt", Chain: "/etc/httpd/conf/ssl.crt/chain.crt", ChainFrom: httpdConf + " line 3", CA: "/etc/httpd/conf/ssl.crt/ca.crt", CAFrom: httpdConf + " line 4"}
	if s.TLS == nil || *s.TLS != want || len(s.Notes) != 1 {
		t.Errorf("main lines: %+v\n%s", s.TLS, items(s.Notes))
	}
	// A ServerRoot in doubt after the one taken is a note.
	s = siteCase(t, "ServerRoot /etc/httpd\n<IfDefine ALT>\nServerRoot /opt/alt\n</IfDefine>\n{site}\n", bareVhost("443", "SSLEngine on\nSSLCertificateFile conf/server.pem\n"))
	if s.TLS == nil || s.TLS.Certificate != "/etc/httpd/conf/server.pem" || len(s.Notes) != 1 || !strings.Contains(s.Notes[0].Text, "ServerRoot /opt/alt: Apache's main server sets this inside <IfDefine ALT>") {
		t.Errorf("ServerRoot in doubt: %+v\n%s", s.TLS, items(s.Notes))
	}
	// An absolute path and a PKCS #11 URI stay as written.
	s = siteCase(t, "ServerRoot /etc/httpd\n{site}\n", bareVhost("443", "SSLEngine on\nSSLCertificateFile pkcs11:object=web-cert\nSSLCertificateChainFile "+interA+"\n"))
	if s.TLS == nil || *s.TLS != (TLSFiles{Certificate: "pkcs11:object=web-cert", Key: "pkcs11:object=web-cert", Chain: interA}) || len(s.Notes) != 0 {
		t.Errorf("absolute and pkcs11: %+v\n%s", s.TLS, items(s.Notes))
	}
	// Without a ServerRoot line, each relative path is a note and stays.
	s = siteCase(t, "{site}\n", bareVhost("443", "SSLEngine on\n"+own))
	notes := []string{
		mainSite + " line 5: SSLCertificateFile conf/ssl.crt/server.crt: a relative path, which Apache reads below its ServerRoot, and the configuration sets no ServerRoot, so Apache read it below the one it was started with or built with (Debian and Ubuntu build in /etc/apache2), which Sifruno does not know, so Sifruno cannot read the file. Name the file by its full path in that line on the old server, then try again.",
		mainSite + " line 6: SSLCertificateKeyFile conf/ssl.key/server.key: a relative path,",
		mainSite + " line 7: SSLCertificateChainFile conf/ssl.crt/chain.crt: a relative path,",
		mainSite + " line 8: SSLCACertificateFile ../pki/tls/certs/ca.crt: a relative path,",
	}
	got := items(s.Notes)
	if s.TLS == nil || s.TLS.Certificate != "conf/ssl.crt/server.crt" || s.TLS.Key != "conf/ssl.key/server.key" || s.TLS.Chain != "conf/ssl.crt/chain.crt" || s.TLS.CA != "../pki/tls/certs/ca.crt" || len(s.Notes) != 4 {
		t.Errorf("no ServerRoot: %+v\n%s", s.TLS, got)
	}
	for _, n := range notes {
		if !strings.Contains(got, n) {
			t.Errorf("no ServerRoot: no note %q in\n%s", n, got)
		}
	}
	// A key in the certificate file is one path, noted once.
	s = siteCase(t, "{site}\n", bareVhost("443", "SSLEngine on\nSSLCertificateFile conf/server.pem\n"))
	if s.TLS == nil || s.TLS.Key != "conf/server.pem" || len(s.Notes) != 1 {
		t.Errorf("one file: %+v\n%s", s.TLS, items(s.Notes))
	}
	s = siteCase(t, "ServerRoot etc/httpd\n{site}\n", bareVhost("443", "SSLEngine on\nSSLCertificateFile conf/server.pem\n"))
	if len(s.Notes) != 1 || !strings.Contains(s.Notes[0].Text, "ServerRoot etc/httpd ("+httpdConf+" line 1) is itself relative") {
		t.Errorf("relative ServerRoot: %s", items(s.Notes))
	}
	// An Apache that lists no files: ServerRoot is not known.
	m, err := ParseApacheMain(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sites, err := ParseApache(mainSite, []byte(bareVhost("443", "SSLEngine on\nSSLCertificateFile conf/server.pem\nSSLCertificateChainFile "+interA+"\n")))
	if err != nil {
		t.Fatal(err)
	}
	m.Inherit(sites)
	if got := items(sites[0].Notes); sites[0].TLS.Certificate != "conf/server.pem" || len(sites[0].Notes) != 1 || !strings.Contains(got, mainSite+" line 1: SSLCertificateFile conf/server.pem: a relative path, which Apache reads below its ServerRoot, and Apache did not list the files it reads, so Sifruno does not know its ServerRoot") {
		t.Errorf("not listed: %+v\n%s", sites[0].TLS, got)
	}
}

func TestAddressPort(t *testing.T) {
	for a, want := range map[string]string{"443": "443", "*:443": "443", "[::]:8443": "8443", "203.0.113.5:80": "80", "_default_:443": "443", "*": "", "[::1]": "", "203.0.113.5": "", "*:x": "", "*:123456": ""} {
		if got := addressPort(a); got != want {
			t.Errorf("addressPort(%q) = %q", a, got)
		}
	}
}
