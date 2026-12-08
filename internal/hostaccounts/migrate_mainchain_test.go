package hostaccounts

import (
	"encoding/base64"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// The chain and CA lines a moved Apache site takes from Apache's main
// server (apacheMain, sitesource.ApacheMain): a virtual host that names no
// chain file or CA file inherits the main server's line, as mod_ssl merges
// them, and its own line wins over the main server's.

const (
	mainConf  = "/etc/httpd/conf/httpd.conf"
	mainChain = "/etc/pki/tls/certs/main-chain.crt"
)

// mainServer answers Apache's list of the files it reads (mainConf, which
// includes chainConfFile at its line 5) and those files: mainConf holding
// the lines given before its Include, and chainConfFile holding vhost. It
// returns the command that reads those files.
func mainServer(t *testing.T, f *fakeMigrate, lines []string, vhost string) string {
	t.Helper()
	if len(lines) > 4 {
		t.Fatal("the Include is at line 5")
	}
	text := strings.Join(lines, "\n") + strings.Repeat("\n", 5-len(lines)) + "Include conf.d/*.conf\n"
	list := "Included configuration files:\n  (*) " + mainConf + "\n    (5) " + chainConfFile + "\n"
	inc, err := sitesource.ParseApacheIncludes([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	command, ok := inc.FilesCommand()
	if !ok {
		t.Fatal("the list names no file to read")
	}
	f.answers[sitesource.ApacheIncludesCommand] = list
	f.answers[command] = "== " + mainConf + "\n" + base64.StdEncoding.EncodeToString([]byte(text)) + "\n== " + chainConfFile + "\n" + base64.StdEncoding.EncodeToString([]byte(vhost)) + "\n"
	return command
}

// TestMainServerChainGivesTheLeafItsChain: a virtual host that names no
// chain file, whose certificate file holds the leaf alone, takes the main
// server's SSLCertificateChainFile, as Apache 2.4.58 sent it, and the
// certificate is copied with that chain. The main server's chain file
// counts in <IfModule ssl_module> as outside it.
func TestMainServerChainGivesTheLeafItsChain(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	for name, lines := range map[string][]string{
		"a main line":        {"SSLCertificateChainFile " + chainFile},
		"in ssl_module":      {"<IfModule ssl_module>", "SSLCertificateChainFile " + chainFile, "</IfModule>"},
		"the last main line": {"SSLCertificateChainFile " + mainChain, "SSLCertificateChainFile " + chainFile},
	} {
		s, f, m, r := chainMove(t, old, "", "", p.leaf, map[string]string{chainFile: p.mid})
		mainServer(t, f, lines, chainApache("", ""))
		copyCertificate(t, s, m, r, old)
		if n := count(f.commands, readFile(t, chainFile)); n != 1 {
			t.Fatalf("%s: the main server's chain file was read %d times", name, n)
		}
		if strings.Contains(strings.Join(f.commands, "\n"), "-- "+mainChain) {
			t.Fatalf("%s: a chain line the last one overrides was read", name)
		}
	}
}

// TestVirtualHostChainWinsOverTheMainServers: the virtual host's own chain
// file is the one read, never the main server's beside it.
func TestVirtualHostChainWinsOverTheMainServers(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	s, f, m, r := chainMove(t, old, chainFile, "", p.leaf, map[string]string{chainFile: p.mid})
	mainServer(t, f, []string{"SSLCertificateChainFile " + mainChain}, chainApache(chainFile, ""))
	copyCertificate(t, s, m, r, old)
	if strings.Contains(strings.Join(f.commands, "\n"), mainChain) {
		t.Fatal("the main server's chain file was read beside the virtual host's own")
	}
}

// TestMainServerCAFileCountsForALeafAlone: with no chain file anywhere,
// the main server's SSLCACertificateFile is what Apache builds the chain
// from, and is read once.
func TestMainServerCAFileCountsForALeafAlone(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	root := string(pemOf("CERTIFICATE", old.root.cert.Raw))
	s, f, m, r := chainMove(t, old, "", "", p.leaf, map[string]string{chainCA: p.mid + root})
	mainServer(t, f, []string{"SSLCACertificateFile " + chainCA}, chainApache("", ""))
	copyCertificate(t, s, m, r, old)
	if n := count(f.commands, readFile(t, chainCA)); n != 1 {
		t.Fatalf("the main server's CA file was read %d times", n)
	}
}

// TestUnusableMainServerChainIsRefusedNamingItsLine: a chain file the
// main server names, which the copy needs and cannot read, is refused
// naming the file and the main server's line, before anything is
// installed.
func TestUnusableMainServerChainIsRefusedNamingItsLine(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	s, f, m, r := chainMove(t, old, "", "", p.leaf, nil)
	mainServer(t, f, []string{"ServerRoot \"/etc/httpd\"", "", "SSLCertificateChainFile " + chainFile}, chainApache("", ""))
	f.fails[readFile(t, chainFile)] = fakeFailure{out: "/usr/bin/head: cannot open '" + chainFile + "' for reading: No such file or directory", code: 1}
	got, err := moveCertificate(s, m, r)
	if got.Copied {
		t.Fatalf("copied: %+v", got)
	}
	sourceRefusal(t, err, p.key, chainFile, "It is the file named in SSLCertificateChainFile, for the certificate's chain, at "+mainConf+" line 3, outside the virtual host's own lines, which Apache applies to it, and the certificate file holds no chain of its own, so the certificate is not copied.")
	unchanged(t, s, r)
}

// TestApacheThatListsNoFilesStillMoves: an Apache whose list fails (a
// configuration error) or whose files cannot be read leaves the move as
// it was without the main server's lines: the virtual host's own chain is
// copied, and a leaf alone is refused as untrusted.
func TestApacheThatListsNoFilesStillMoves(t *testing.T) {
	old := newOldCertificate(t, leafSpec{dns: blogNames})
	p := panelPEMOf(t, old)
	s, f, m, r := chainMove(t, old, chainFile, "", p.leaf, map[string]string{chainFile: p.mid})
	f.fails[sitesource.ApacheIncludesCommand] = fakeFailure{out: "AH00526: Syntax error on line 3 of " + mainConf, code: 1}
	copyCertificate(t, s, m, r, old)

	s, f, m, r = chainMove(t, old, "", "", p.leaf, nil)
	files := mainServer(t, f, []string{"SSLCertificateChainFile " + chainFile}, chainApache("", ""))
	delete(f.answers, files)
	f.fails[files] = fakeFailure{out: "/usr/bin/base64: write error", code: 1}
	if got, err := moveCertificate(s, m, r); err != nil || got.Copied || got.Refused != "untrusted" {
		t.Fatalf("the files not read: %+v %v", got, err)
	}
}
