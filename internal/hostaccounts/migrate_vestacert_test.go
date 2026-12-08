package hostaccounts

import (
	"context"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// vestaWay is stat's answer over the way to VestaCP's copy of a site's
// file, as VestaCP's installer, v-add-user and v-add-web-domain-ssl leave
// it: root's folders, data/users 750, the user's data folder and its ssl
// folder 770, the file 660. bad replaces the line of one part.
func vestaWay(copy string, bad map[string]string) string {
	var b strings.Builder
	parts := strings.Split(strings.TrimPrefix(copy, "/"), "/")
	for i := range parts {
		part := "/" + strings.Join(parts[:i+1], "/")
		line := part + "|directory|root|0|0|755"
		switch {
		case i == len(parts)-1:
			line = part + "|regular file|root|0|0|660"
		case part == "/usr/local/vesta/data/users":
			line = part + "|directory|root|0|0|750"
		case strings.HasPrefix(part, "/usr/local/vesta/data/users/"):
			line = part + "|directory|root|0|0|770"
		}
		if x, ok := bad[part]; ok {
			line = part + "|" + x
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// TestMoveCopiesVestaCPCertificateFromItsOwnCopy: VestaCP's nginx names
// /home/USER/conf/web/ssl.DOMAIN.pem and .key, copies in the user's own
// home. The broker reads VestaCP's copies in /usr/local/vesta/data instead,
// once stat says root alone may change the way to them, never reads below
// the home, and a refusal names VestaCP's copy.
func TestMoveCopiesVestaCPCertificateFromItsOwnCopy(t *testing.T) {
	const home = "/home/admin/conf/web/ssl.blog.example.test"
	const data = "/usr/local/vesta/data/users/admin/ssl/blog.example.test"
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
		f.answers[way(t, ".pem")] = vestaWay(data+".pem", nil)
		f.answers[way(t, ".key")] = vestaWay(data+".key", nil)
		// v-add-web-domain-ssl writes the .pem as the .crt and the .ca.
		f.answers[readFile(t, home+".pem")] = p.leaf + p.mid
		f.answers[readFile(t, home+".key")] = p.key
	})
	copyCertificate(t, s, m, r, old)
	commands := strings.Join(f.commands, "\n")
	if strings.Contains(commands, "/home/admin/conf") {
		t.Fatalf("a command named the home:\n%s", commands)
	}
	if !strings.HasSuffix(readFile(t, home+".key"), " -- "+data+".key") {
		t.Fatalf("the key is read from %s", readFile(t, home+".key"))
	}
	if i, j := strings.Index(commands, way(t, ".key")), strings.Index(commands, readFile(t, home+".key")); i < 0 || j < i {
		t.Fatal("the key was read before its way was checked")
	}

	// A folder the user's group may write is refused before root reads
	// anything there, naming VestaCP's copy.
	s, f, m, r = panelSite(t, old, func(f *fakeMigrate) {
		f.answers[sitesource.NginxDumpCommand] = nginxTLS(t, home+".pem", home+".key")
		f.answers[way(t, ".pem")] = vestaWay(data+".pem", map[string]string{"/usr/local/vesta/data/users/admin/ssl": "directory|root|0|1001|770"})
		f.answers[readFile(t, home+".pem")] = p.leaf + p.mid
	})
	_, err := s.migrateCertificate(context.Background(), r.Account.ID, MigrateCertificateInput{Migration: m.ID, ExpectedRevision: r.Account.Revision, Reason: "Move a website here"}, "test operator")
	sourceRefusal(t, err, p.key, "/usr/local/vesta/data/users/admin/ssl, on the way to VestaCP's copy of "+home+".pem, is a link, is not a plain folder or file, or a user other than root may change it", "Give it to root and take others' write away on the old server, then try again.")
	if count(f.commands, readFile(t, home+".pem")) != 0 {
		t.Fatal("root read the file after its way was refused")
	}

	// A server without VestaCP's copy is said so, and nothing is read.
	s, f, m, r = panelSite(t, old, func(f *fakeMigrate) {
		f.answers[sitesource.NginxDumpCommand] = nginxTLS(t, home+".pem", home+".key")
		f.fails[way(t, ".pem")] = fakeFailure{out: "/usr/bin/stat: cannot statx '/usr/local/vesta': No such file or directory", code: 1}
	})
	_, err = s.migrateCertificate(context.Background(), r.Account.ID, MigrateCertificateInput{Migration: m.ID, ExpectedRevision: r.Account.Revision, Reason: "Move a website here"}, "test operator")
	sourceRefusal(t, err, p.key, "VestaCP's copy "+data+".pem of "+home+".pem, or a folder on its way, is not on the old server.")
	if count(f.commands, readFile(t, home+".pem")) != 0 {
		t.Fatal("root read a file whose way is not there")
	}
}
