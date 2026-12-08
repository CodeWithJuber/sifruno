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
	before, _, ok := strings.Cut(top, "{site}")
	if !ok {
		t.Fatalf("no {site} in %q", top)
	}
	at := strings.Count(before, "\n") + 1
	list := "Included configuration files:\n  (*) " + httpdConf + "\n    (" + strconv.Itoa(at) + ") " + mainSite + "\n"
	files := map[string]string{httpdConf: strings.Replace(top, "{site}", "Include conf.d/example.com.conf", 1), mainSite: mainVhost(vhostLines)}
	sites := inherited(t, list, files, mainSite)
	if len(sites) != 1 || sites[0].TLS == nil {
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
		mainSite + " line 7: The virtual host includes " + userFile + ", and Sifruno did not read it: it is outside the folders Sifruno reads Apache's configuration from (/etc/httpd, /etc/apache2, /usr/local/apache/conf and DirectAdmin's users' folders). A certificate chain or CA file it may name for the virtual host is not known." + untrustedNote,
		httpdConf + " line 2: Apache reads " + custom + " outside its virtual hosts, and Sifruno did not read it: it is outside the folders Sifruno reads Apache's configuration from (/etc/httpd, /etc/apache2, /usr/local/apache/conf and DirectAdmin's users' folders). A certificate chain or CA file it may set for every virtual host is not known." + untrustedNote,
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
