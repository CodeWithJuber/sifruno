package sitesource

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// olsBlogContexts are two contexts an administrator added to example.com's
// vhost.conf in CyberPanel's vHost Conf editor to give its WordPress in
// /blog/ PHP settings of its own: /blog/ as OpenLiteSpeed's documentation
// shows a static context, and /blog/wp-admin/ as CyberPanel writes the
// contexts it makes (plogical/vhostConfs.py OLSPPConf: its location, an
// empty rewrite block and addDefaultCharset off).
const olsBlogContexts = `
context /blog/ {
  allowBrowse             1
  phpIniOverride  {
php_value memory_limit 512M
php_admin_value upload_max_filesize 64M
php_value max_input_vars 3000
php_value max_execution_time 300
php_value session.save_path /var/lib/php/sessions
php_value disable_functions exec
php_value auto_prepend_file /home/example.com/public_html/blog/wordfence-waf.php
  }
}

context /blog/wp-admin/ {
  location                /home/example.com/public_html/blog/wp-admin
  allowBrowse             1

  rewrite  {

  }
  addDefaultCharset       off

  phpIniOverride  {
php_value memory_limit 768M
php_value upload_max_filesize 128M
php_flag display_errors On
  }
}

vhssl  {`

// olsFolderSettings is a site's PHP folders as "path name=value" lines,
// locked ones marked, each with the line it came from.
func olsFolderSettings(folders []htaccess.FolderPHP) []string {
	var out []string
	for _, f := range folders {
		for _, s := range f.Settings {
			line := fmt.Sprintf("%s %s=%s (%s line %d)", f.Path, s.Name, s.Value, s.File, s.Line)
			if s.Admin {
				line += " locked"
			}
			out = append(out, line)
		}
	}
	return out
}

func TestParseOLSReadsContextsThatOnlySetPHP(t *testing.T) {
	// The virtual host locks max_execution_time.
	master := strings.Replace(olsCyberPanelMaster, "php_value memory_limit 256M\n", "php_value memory_limit 256M\nphp_admin_value max_execution_time 60\n", 1)
	master = strings.Replace(master, "\nvhssl  {", olsBlogContexts, 1)
	s := olsCyberPanelWith(t, olsCyberPanelHTTPD, master)["example.com"]
	if len(s.Refused) != 0 {
		t.Fatalf("refused:\n%s", items(s.Refused))
	}
	at := func(text string) int { return olsLineOf(t, master, text) }
	want := []string{
		fmt.Sprintf("/blog/ max_input_vars=3000 (%s line %d)", olsMasterFile, at("php_value max_input_vars 3000")),
		fmt.Sprintf("/blog/ memory_limit=512M (%s line %d)", olsMasterFile, at("php_value memory_limit 512M")),
		fmt.Sprintf("/blog/ upload_max_filesize=64M (%s line %d) locked", olsMasterFile, at("php_admin_value upload_max_filesize 64M")),
		fmt.Sprintf("/blog/wp-admin/ display_errors=on (%s line %d)", olsMasterFile, at("php_flag display_errors On")),
		fmt.Sprintf("/blog/wp-admin/ memory_limit=768M (%s line %d)", olsMasterFile, at("php_value memory_limit 768M")),
	}
	if got := olsFolderSettings(s.PHPFolders); !slices.Equal(got, want) {
		t.Fatalf("folders\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	wantNotes := []string{
		olsAt(t, olsMasterFile, master, "php_value max_execution_time 300") + ": The PHP setting max_execution_time in the virtual host's context for the folder /blog/ is not carried: the virtual host sets it with a php_admin line, which a context's php_value line cannot change, so the line did nothing there.",
		olsAt(t, olsMasterFile, master, "php_value disable_functions exec") + ": The PHP setting disable_functions in the virtual host's context for the folder /blog/ is not carried: ",
		olsAt(t, olsMasterFile, master, "context /blog/ {") + ": The virtual host's context for the folder /blog/ told PHP where the old server keeps its error log, sessions, caches or temporary files (session.save_path); this server's PHP keeps the website's in folders of its own.",
		olsAt(t, olsMasterFile, master, "php_value upload_max_filesize 128M") + ": The PHP setting upload_max_filesize in the virtual host's context for the folder /blog/wp-admin/ is not carried: the virtual host's context for the folder /blog/ sets it with a php_admin line, which a context below it cannot change with a php_value line, so the line did nothing there.",
	}
	notes := strings.Split(items(s.Notes), "\n")
	if len(notes) != len(wantNotes) {
		t.Fatalf("notes:\n%s", items(s.Notes))
	}
	for i, w := range wantNotes {
		if !strings.HasPrefix(notes[i], w) {
			t.Errorf("note %d\n%s\nwant\n%s", i, notes[i], w)
		}
	}
	if len(s.PHPFolderWarnings) != 1 || s.PHPFolderWarnings[0].Directive != "auto_prepend_file" || s.PHPFolderWarnings[0].Line != at("php_value auto_prepend_file") || s.PHPFolderWarnings[0].File != olsMasterFile {
		t.Fatalf("warnings %+v", s.PHPFolderWarnings)
	}
	// The virtual host's own lines are read as before.
	if len(s.PHP) != 4 || s.PHPClipped {
		t.Fatalf("virtual host lines %+v", s.PHP)
	}
	// What the site carries is what the broker records.
	for _, f := range s.PHPFolders {
		for _, p := range f.Settings {
			if !htaccess.CarriedPHPSetting(p) {
				t.Errorf("%s %+v is not a setting the broker records", f.Path, p)
			}
		}
	}
}

// A context is read as one that only sets PHP only when nothing else in it
// changes what the folder does; any other keeps today's refusal.
func TestParseOLSContextsThatDoMoreStayRefused(t *testing.T) {
	const php = "  phpIniOverride  {\nphp_value memory_limit 512M\n  }\n"
	for _, c := range []struct {
		name, context string
		// folder is the folder read, or refused the start of the refusal.
		folder, refused string
	}{
		{name: "the default location written out", context: "context /blog/ {\n  location $DOC_ROOT/blog/\n" + php + "}\n", folder: "/blog/"},
		{name: "the folder by its absolute path", context: "context /blog/ {\n  location /home/example.com/public_html/blog\n" + php + "}\n", folder: "/blog/"},
		{name: "a location below the document root", context: "context /blog/ {\n  location blog/\n" + php + "}\n", folder: "/blog/"},
		{name: "an empty location", context: "context /blog/ {\n  location\n" + php + "}\n", folder: "/blog/"},
		{name: "type null", context: "context /blog/ {\n  type NULL\n" + php + "}\n", folder: "/blog/"},
		{name: "an empty override", context: "context /blog/ {\n  allowBrowse 1\n  phpIniOverride  {\n  }\n}\n"},
		{name: "a static type", context: "context /blog/ {\n  type static\n" + php + "}\n", refused: "context /blog/: the virtual host sets this path up its own way."},
		{name: "a regular expression", context: "context exp:^/blog/ {\n" + php + "}\n", refused: "context exp:^/blog/: the virtual host sets this path up its own way."},
		{name: "a URI that is no folder", context: "context /blog {\n" + php + "}\n", refused: "context /blog: the virtual host sets this path up its own way."},
		{name: "the root", context: "context / {\n" + php + "}\n", refused: "context /: the virtual host sets this path up its own way."},
		{name: "another folder", context: "context /blog/ {\n  location /home/example.com/public_html/other/\n" + php + "}\n", refused: "context /blog/: the virtual host serves this path from another folder."},
		{name: "another relative folder", context: "context /blog/ {\n  location other/\n" + php + "}\n", refused: "context /blog/: the virtual host serves this path from another folder."},
		{name: "a password", context: "context /blog/ {\n  realm wpadmin\n" + php + "}\n", refused: "context /blog/: the virtual host asks visitors for a password for this path."},
		{name: "closed", context: "context /blog/ {\n  allowBrowse 0\n" + php + "}\n", refused: "context /blog/: the virtual host closes this path to visitors."},
		{name: "rewrite settings", context: "context /blog/ {\n  rewrite  {\n    enable 0\n  }\n" + php + "}\n", refused: "context /blog/: the virtual host has rewrite settings of its own for this path."},
		{name: "a charset", context: "context /blog/ {\n  addDefaultCharset on\n" + php + "}\n", refused: "context /blog/: the virtual host sets this path up its own way."},
		{name: "index files", context: "context /blog/ {\n  indexFiles index.html\n" + php + "}\n", refused: "context /blog/: the virtual host sets this path up its own way."},
		{name: "two overrides", context: "context /blog/ {\n" + php + php + "}\n", refused: "context /blog/: the virtual host sets this path up its own way."},
		{name: "PHP turned off", context: "context /blog/uploads/ {\n  phpIniOverride  {\nphp_admin_flag engine off\n  }\n}\n",
			refused: "context /blog/uploads/: php_admin_flag engine off: the old server's LSPHP answered every PHP file in this folder with \"Forbidden\", and this server would run them. Sifruno does not move a website whose scripts were off in a folder."},
		{name: "two contexts for one path", context: "context /blog/ {\n" + php + "}\ncontext /blog/ {\n" + php + "}\n",
			refused: "context /blog/: the virtual host has more than one context for this path, and which one OpenLiteSpeed kept is not known, so what the website's PHP was set to there is not known. Keep one of them on the old server, then move the website again."},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := olsMasterWith(t, "\nvhssl  {", "\n"+c.context+"vhssl  {")
			master := strings.Replace(olsCyberPanelMaster, "\nvhssl  {", "\n"+c.context+"vhssl  {", 1)
			if c.refused != "" {
				line := olsLineOf(t, master, strings.Split(c.context, "\n")[0])
				if strings.Contains(c.refused, "engine off") {
					line = olsLineOf(t, master, "php_admin_flag engine off")
				}
				if want := fmt.Sprintf("%s line %d: %s", olsMasterFile, line, c.refused); !strings.HasPrefix(items(s.Refused), want) || len(s.PHPFolders) != 0 {
					t.Fatalf("refused:\n%s\nwant\n%s\nfolders %+v", items(s.Refused), want, s.PHPFolders)
				}
				return
			}
			if len(s.Refused) != 0 || len(s.Notes) != 0 {
				t.Fatalf("refused:\n%s\nnotes:\n%s", items(s.Refused), items(s.Notes))
			}
			got := ""
			for _, f := range s.PHPFolders {
				got += f.Path
			}
			if got != c.folder {
				t.Fatalf("folders %+v, want %q", s.PHPFolders, c.folder)
			}
		})
	}
}

// What the copy does not write, and what Sifruno does not read, is a note
// naming the context; the site still moves.
func TestParseOLSContextPHPThatDoesNotCarry(t *testing.T) {
	many := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString("php_value s" + strconv.Itoa(i) + " 1\n")
		}
		return b.String()
	}
	for _, c := range []struct {
		// vhost are lines added to the virtual host's phpIniOverride.
		name, vhost, context, where, note string
	}{
		{name: "a folder the copy does not write", context: "context /.private/ {\n  phpIniOverride  {\nphp_value memory_limit 512M\n  }\n}\n",
			where: "php_value memory_limit 512M", note: "The PHP settings the old server gave the folder /.private/ are not carried: this server writes PHP settings only for a folder whose names use letters, digits and . _ @ ~ - and do not start with a dot"},
		{name: "a context with more lines than Sifruno reads", context: "context /blog/ {\n  phpIniOverride  {\n" + many(MaxPoolPHPLines+1) + "  }\n}\n",
			where: "context /blog/", note: "The PHP settings of the virtual host's context for the folder /blog/ are not carried: it sets more PHP settings than Sifruno reads (128)."},
		{name: "a virtual host with more lines than Sifruno reads", vhost: many(MaxPoolPHPLines), context: "context /blog/ {\n  phpIniOverride  {\nphp_value memory_limit 512M\n  }\n}\n",
			where: "context /blog/", note: "The PHP settings of the virtual host's context for the folder /blog/ are not carried: the virtual host sets more PHP settings than Sifruno reads (128), so which of them it locked is not known."},
	} {
		t.Run(c.name, func(t *testing.T) {
			master := strings.Replace(olsCyberPanelMaster, "php_value memory_limit 256M\n", "php_value memory_limit 256M\n"+c.vhost, 1)
			master = strings.Replace(master, "\nvhssl  {", "\n"+c.context+"vhssl  {", 1)
			s := olsCyberPanelWith(t, olsCyberPanelHTTPD, master)["example.com"]
			if c.vhost != "" && !s.PHPClipped {
				t.Fatalf("the virtual host's lines are not clipped: %d", len(s.PHP))
			}
			if want := olsAt(t, olsMasterFile, master, c.where) + ": " + c.note; len(s.Refused) != 0 || len(s.PHPFolders) != 0 || !strings.Contains(items(s.Notes), want) {
				t.Fatalf("refused:\n%s\nnotes:\n%s\nwant\n%s\nfolders %+v", items(s.Refused), items(s.Notes), want, s.PHPFolders)
			}
		})
	}
}

// A context's PHP lines from another file are refused, as the virtual
// host's are: they are read as the virtual host file's own.
func TestParseOLSContextPHPInAnotherFileIsRefused(t *testing.T) {
	const extra = "/usr/local/lsws/conf/blogphp.conf"
	master := strings.Replace(olsCyberPanelMaster, "\nvhssl  {", "\ncontext /blog/ {\n  phpIniOverride  {\ninclude "+extra+"\n  }\n}\nvhssl  {", 1)
	s := olsSites(t, olsAnswer(olsServerConfig, olsCyberPanelHTTPD, olsMasterFile, master, extra, "php_value memory_limit 512M\n"))["example.com"]
	if want := extra + " line 1: phpIniOverride: some of the context's PHP settings are in " + extra + ", and this version reads them only in the virtual host's own file"; !strings.HasPrefix(items(s.Refused), want) || len(s.PHPFolders) != 0 {
		t.Fatalf("refused:\n%s\nfolders %+v", items(s.Refused), s.PHPFolders)
	}
}

// A DirectAdmin virtual host, whose lines stand in the user's
// openlitespeed.conf, reads a context that only sets PHP the same way; its
// LSPHP reads .user.ini files too, which the move lays over the contexts
// (htaccess.LayFolderPHP).
func TestParseOLSReadsDirectAdminContextsThatOnlySetPHP(t *testing.T) {
	files := daFiles()
	const context = "  context /blog/ {\n    allowBrowse 1\n    phpIniOverride {\n      php_value memory_limit 512M\n      php_admin_value max_execution_time 120\n      php_value sendmail_path /usr/sbin/sendmail\n    }\n  }\n"
	bob := strings.Replace(files[daUserFile], "  include /etc/openlitespeed/httpd-alias.conf\n", context+"  include /etc/openlitespeed/httpd-alias.conf\n", 1)
	files[daUserFile] = bob
	sites, err := ParseOLS(daAnswer(files))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(sites, func(s OLSSite) bool { return s.Name == "example.com-80" })
	s := sites[i]
	want := []string{
		fmt.Sprintf("/blog/ max_execution_time=120 (%s line %d) locked", daUserFile, olsLineOf(t, bob, "php_admin_value max_execution_time 120")),
		fmt.Sprintf("/blog/ memory_limit=512M (%s line %d)", daUserFile, olsLineOf(t, bob, "php_value memory_limit 512M")),
	}
	if got := olsFolderSettings(s.PHPFolders); !slices.Equal(got, want) || len(s.Refused) != 0 || !s.UserINI {
		t.Fatalf("folders %q, refused:\n%s", got, items(s.Refused))
	}
	// sendmail_path is the virtual host's, locked: the context's line did
	// nothing there.
	if note := olsAt(t, daUserFile, bob, "php_value sendmail_path") + ": The PHP setting sendmail_path in the virtual host's context for the folder /blog/ is not carried: "; !strings.Contains(items(s.Notes), note) {
		t.Fatalf("notes:\n%s", items(s.Notes))
	}
}
