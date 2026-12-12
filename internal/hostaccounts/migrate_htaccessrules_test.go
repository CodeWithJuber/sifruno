package hostaccounts

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
	"sifruno/internal/sitesource"
)

// A move from another Linux server warns of a .htaccess whose other rules
// the old server's AllowOverride did not let it hold: Apache answered its
// folder with 500 ("RewriteRule not allowed here"), or Nonfatal made it
// skip the line, and the copy applies the rules all the same. The warning
// is the plan's; what the move carries does not change.
func TestServerMoveWarnsOfRulesAllowOverrideRefused(t *testing.T) {
	authConfig := "    <Directory /var/www/blog>\n        AllowOverride AuthConfig\n    </Directory>\n"
	nonfatal := strings.Replace(authConfig, "AuthConfig", "AuthConfig Nonfatal=Override", 1)
	all := strings.Replace(authConfig, "AuthConfig", "All", 1)
	modules := []string{"mpm_prefork_module", "php_module", "rewrite_module", "headers_module", "authz_core_module"}
	files := map[string]string{
		"old/.htaccess":      "RewriteEngine On\nRewriteRule ^a\\.html$ /b.html [R=301,L]\n",
		"old/deep/.htaccess": "Header set X-Content-Type-Options nosniff\n",
	}
	for _, tc := range []struct {
		name, body string
		modules    []string
		want       []string
	}{
		{"AuthConfig", authConfig, modules, []string{
			"old/.htaccess line 1 (RewriteEngine): the old server's Apache answered the folder /old/ and those below it with 500 (RewriteEngine not allowed there): AllowOverride AuthConfig (" + rootVhostConf + " line 5) holds there and does not allow RewriteEngine (it needs FileInfo). The copy applies the rules Sifruno carries from this file, so that folder will answer here: check it before cutover.",
			"old/deep/.htaccess line 1 (Header): the old server's Apache answered the folder /old/deep/ and those below it with 500 (Header not allowed there): AllowOverride AuthConfig (" + rootVhostConf + " line 5) holds there and does not allow Header (it needs FileInfo). The copy applies the rules Sifruno carries from this file, so that folder will answer here: check it before cutover.",
		}},
		{"AuthConfig Nonfatal=Override", nonfatal, modules, []string{
			"old/.htaccess line 1 (RewriteEngine): the old server's Apache skipped RewriteEngine at line 1 of this file, and 1 more line, for the folder /old/",
			"old/deep/.htaccess line 1 (Header): the old server's Apache skipped Header at line 1 of this file for the folder /old/deep/",
		}},
		{"All", all, modules, nil},
		{"All, without mod_headers", all, modules[:3], []string{
			"old/deep/.htaccess line 1 (Header): the old server's Apache answered the folder /old/deep/ and those below it with 500 (Invalid command 'Header'): Header belongs to mod_headers (headers_module)",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site := debianRootSite(t, tc.body, true, tc.modules...)
			scanned := scannedSite(t, files)
			conv := htaccess.ConvertSite(scanned)
			if !conv.Native {
				t.Fatalf("conversion %+v", conv)
			}
			before := htaccess.ConvertSite(scanned)
			items := notesText(serverPHPSettings(&conv, scanned, site))
			var got []string
			for _, w := range conv.Warnings {
				got = append(got, tierWhere(w.File, w.Line, w.Directive)+": "+w.Reason)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("warnings:\n%s\nwant %d", strings.Join(got, "\n"), len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.HasPrefix(got[i], w) {
					t.Errorf("warning %d:\n%s\nwant\n%s", i, got[i], w)
				}
			}
			if strings.Contains(items, "old/") {
				t.Errorf("plan notes on the files: %s", items)
			}
			// What the move carries does not change.
			if !reflect.DeepEqual(conv.Rules, before.Rules) || !reflect.DeepEqual(migrationMoved(conv), migrationMoved(before)) || !reflect.DeepEqual(conv.Redirects, before.Redirects) {
				t.Errorf("carried %+v %+v, want %+v %+v", conv.Rules, migrationMoved(conv), before.Rules, migrationMoved(before))
			}
		})
	}

	// A file whose PHP line the plan warns of already is not warned of
	// twice.
	site := debianRootSite(t, strings.Replace(authConfig, "AuthConfig", "FileInfo", 1), true, modules...)
	scanned := scannedSite(t, map[string]string{"old/.htaccess": "php_value memory_limit 64M\nOptions -Indexes\n"})
	conv := htaccess.ConvertSite(scanned)
	serverPHPSettings(&conv, scanned, site)
	if len(conv.Warnings) != 1 || conv.Warnings[0].Directive != "php_value memory_limit" {
		var got []string
		for _, w := range conv.Warnings {
			got = append(got, w.File+" line "+strconv.Itoa(w.Line)+" ("+w.Directive+"): "+w.Reason)
		}
		t.Errorf("warnings:\n%s", strings.Join(got, "\n"))
	}

	// nginx: no warning.
	scanned = scannedSite(t, files)
	conv = htaccess.ConvertSite(scanned)
	serverPHPSettings(&conv, scanned, sitesource.ServerSite{Server: "nginx", PHPPass: "unix:/run/php/php8.3-fpm.sock"})
	if len(conv.Warnings) != 0 {
		t.Errorf("nginx: %+v", conv.Warnings)
	}
}
