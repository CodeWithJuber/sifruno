package cyberbackup

import (
	"slices"
	"strings"
	"testing"

	"sifruno/internal/cpsource"
	"sifruno/internal/sitesource"
)

func vhost(root string) member { return file("vhost.conf", "docRoot                   "+root+"\n") }

func TestDocumentRoot(t *testing.T) {
	for _, root := range []string{"$VH_ROOT/public_html", "/home/example.com/public_html/", `"$VH_ROOT/public_html/"`} {
		if _, _, err := read(t, backup(t, vhost(root))); err != nil {
			t.Error(root, err)
		}
	}
	for name, c := range map[string]struct {
		change []member
		want   string
	}{
		"a folder below":  {[]member{vhost("$VH_ROOT/public_html/public")}, "$VH_ROOT/public_html/public"},
		"a folder beside": {[]member{vhost("$VH_ROOT/app/public")}, "$VH_ROOT/app/public"},
		"apache":          {[]member{file("apache.conf", "DocumentRoot /home/example.com/public_html/web\n")}, "public_html/web"},
		"a later one":     {[]member{file("vhost.conf", "docRoot $VH_ROOT/public_html\ndocroot $VH_ROOT/x\n")}, "$VH_ROOT/x"},
		"a context":       {[]member{file("vhost.conf", "docRoot $VH_ROOT/public_html\ncontext / {\n  type NULL\n  location $VH_ROOT/public_html/web/\n}\n")}, "$VH_ROOT/public_html/web"},
		"a pattern":       {[]member{file("vhost.conf", "docRoot $VH_ROOT/public_html\ncontext exp:^/(.*)$ {\n  location $VH_ROOT/app/$1\n}\n")}, "$VH_ROOT/app/$1"},
		"only a context":  {[]member{file("vhost.conf", "context / {\n  location $VH_ROOT/public_html\n}\n")}, "name no document root"},
		"none named":      {[]member{file("vhost.conf", "vhDomain $VH_NAME\n")}, "name no document root"},
		"another name": {[]member{file("second.org.vhost.conf", "docRoot /home/example.com/public_html/public\n"),
			file("meta.xml", metaXML("<ChildDomains>", `<ChildDomains><domain><domain>second.org</domain><path>/home/example.com/public_html</path></domain>`))}, "serves second.org from"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := read(t, backup(t, c.change...))
			refused(t, err, c.want)
		})
	}
}

func TestWebsiteOfAProgramIsRefused(t *testing.T) {
	const root = "docRoot $VH_ROOT/public_html\n"
	for name, conf := range map[string]string{
		"a context":       root + "context / {\n  type proxy\n  handler node\n}\n",
		"an app server":   root + "context / {\n  type                    appserver\n  location $VH_ROOT/public_html\n}\n",
		"a rewrite rule":  root + "rewrite {\n rules <<<END_rules\nREWRITERULE ^(.*)$ HTTP://node/$1 [P,L]\nEND_rules\n}\n",
		"another pattern": root + "RewriteRule ^/?(.+) http://127.0.0.1:3000/$1 [proxy]\n",
		"no pattern":      root + "RewriteRule ( http://127.0.0.1:3000/ [P]\n",
	} {
		_, _, err := read(t, backup(t, file("vhost.conf", conf)))
		if refused(t, err, "to a program"); t.Failed() {
			t.Fatal(name)
		}
	}
	for _, conf := range []string{"ProxyPass / http://127.0.0.1:3000/\n", "ProxyPassMatch ^/(.*)$ http://127.0.0.1:3000/$1\n"} {
		_, _, err := read(t, backup(t, file("apache.conf", conf)))
		refused(t, err, "to a program")
	}
	// CyberPanel's own Apache, and a program for a part of the website.
	for name, conf := range map[string]string{
		"apache":   "REWRITERULE ^(.*)$ HTTP://apachebackend/$1 [P,L]\nREWRITERULE ^(.*)$ HTTP://proxyApacheBackendSSL/$1 [P,L]\n",
		"a part":   "RewriteRule ^/?api/(.*)$ http://127.0.0.1:3000/$1 [P]\ncontext /ws {\n type proxy\n}\nProxyPass /ws ws://127.0.0.1:3000/\nProxyPass / !\n",
		"no proxy": "context / {\n  type NULL\n  location $DOC_ROOT/\n  allowBrowse 1\n}\nscripthandler {\n add lsapi:x php\n}\n",
		"another":  "context /.well-known/acme-challenge {\n  location /usr/local/lsws/Example/html/.well-known/acme-challenge\n  type NULL\n}\n",
	} {
		if _, _, err := read(t, backup(t, file("vhost.conf", root+conf))); err != nil {
			t.Error(name, err)
		}
	}
}

func TestMissingSettingsAreRefused(t *testing.T) {
	_, _, err := read(t, backup(t, member{name: "vhost.conf"}))
	refused(t, err, "no web server settings (vhost.conf) of example.com")
	inside := file("meta.xml", metaXML("<path>/home/example.com/shop.example.com</path>", "<path>/home/example.com/public_html/shop</path>"))
	_, _, err = read(t, backup(t, inside))
	refused(t, err, "of shop.example.com")
	if _, _, err = read(t, backup(t, inside, file("shop.example.com.vhost.conf", "docRoot /home/example.com/public_html/shop\n"))); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsThatRestrict(t *testing.T) {
	for name, conf := range map[string]string{
		"include":           "include /usr/local/lsws/conf/private.conf\n",
		"Include":           "Include conf/private.conf\n",
		"IncludeOptional":   "IncludeOptional conf/private/*.conf\n",
		"another section":   "<DirectoryMatch \"^/home/example.com/public_html/private\">\n Require all denied\n</DirectoryMatch>\n",
		"another pattern":   "<FilesMatch \"\\.pdf$\">\n Require all denied\n</FilesMatch>\n",
		"allowBrowse no":    "context /p {\n allowBrowse no\n}\n",
		"allowBrowse 00":    "context /p {\n allowBrowse 00\n}\n",
		"R=401":             "RewriteRule ^admin - [R=401]\n",
		"R=404":             "RewriteRule ^private - [NC,R=404,L]\n",
		"Redirect 404":      "Redirect 404 /private\n",
		"rules on the line": "rewrite {\n enable 1\n rules RewriteRule ^private - [F]\n}\n",
		"after a brace":     "context / {\n} realm x {\n",
		"after two braces":  "}}realm x {\n",
		"continued":         "AuthType\\\n Basic\n",
		"continued word":    "rea\\\nlm x {\n",
		"continued comment": "# note \\\nrealm x {\n",
		"byte order mark":   "\ufeffrealm x {\n",
		"authorizer":        "context /p {\n authorizer x\n}\n",
		"clientVerify":      "vhssl {\n clientVerify 2\n}\n",
		"SSLVerifyClient":   "SSLVerifyClient require\n",
		"F":                 "rewrite {\n rules <<<END_rules\nRewriteCond %{REMOTE_ADDR} !^10\\.\nRewriteRule .* - [F,L]\nEND_rules\n}\n",
		"R=403":             "RewriteRule ^admin - [R=403,L]\n",
		"G":                 "REWRITERULE ^old - [NC, G]\n",
		"R=410":             "RewriteRule ^old - [redirect=410]\n",
		"own rule changed":  "# BEGIN CyberPanel sensitive-file denials\nRewriteRule ^private - [F,L]\n# END CyberPanel sensitive-file denials\n",
		"Redirect 403":      "Redirect 403 /private\n",
		"RedirectMatch":     "RedirectMatch 403 ^/private\n",
		"Redirect gone":     "Redirect gone /old\n",
		"statusCode":        "context /p {\n type redirect\n statusCode 403\n}\n",
	} {
		if !restricts([]byte(conf)) {
			t.Errorf("%s: not seen", name)
		}
	}
	// The shapes of CyberPanel's own settings, and rules that close nothing.
	for name, conf := range map[string]string{
		"defaults": defaultConfs,
		"own rules": "rewrite {\n rules <<<END_rules\nRewriteRule (^|/)\\.env - [F,L]\nRewriteRule (^|/)\\.git(/|$) - [F,L]\n" +
			"RewriteRule (^|/)\\.htpasswd$ - [F,L]\n        RewriteRule (^|/)\\.user\\.ini$ - [F,L]\nRewriteRule (^|/)\\.htaccess$ - [F,L]\n  END_rules\n}\n",
		"other rules": "RewriteRule ^(.*)$ https://example.com/$1 [R=301,L]\nREWRITERULE ^(.*)$ HTTP://apachebackend/$1 [P,L]\nRedirect 301 /a /b\n",
		"no client":   "SSLVerifyClient none\nclientVerify 0\nallowBrowse             1\n",
	} {
		if restricts([]byte(conf)) {
			t.Errorf("%s: refused", name)
		}
	}
	_, _, err := read(t, backup(t, file("apache.conf", "RedirectMatch 403 ^/private\n")))
	refused(t, err, "an error such as 403")
}

func TestLargeSettingsFileIsNamed(t *testing.T) {
	_, _, err := read(t, backup(t, file("vhost.conf", strings.Repeat("# x\n", 1<<19))))
	refused(t, err, "vhost.conf is larger than 1 MiB")
}

func TestSuspendedChildIsNoAlias(t *testing.T) {
	a, _, err := read(t, backup(t, file("second.org.vhost.conf", "docRoot /home/example.com/public_html\n"),
		file("meta.xml", metaXML("<ChildDomains>", `<ChildDomains><domain><domain>second.org</domain><path>/home/example.com/public_html</path><state>0</state></domain>`))))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(a.Site.Aliases, "second.org") || !strings.Contains(notes(a), "second.org is suspended") {
		t.Fatal(a.Site.Aliases, notes(a))
	}
}

func TestOldPathIsNamed(t *testing.T) {
	a, _, err := read(t, backup(t))
	if err != nil {
		t.Fatal(err)
	}
	if all := notes(a); !strings.Contains(all, "was /home/example.com on the old server and is /home/exam here") {
		t.Fatal(all)
	}
}

func TestRenamedDatabaseNameAndUser(t *testing.T) {
	const random = "x7Kd92LmQpRt4a"
	wp := func(name, user string) member {
		return file("public_html/public_html/wp-config.php", wpConfig(name, user, "localhost"))
	}
	// A user's name, which the panel also asks for, holds 47 characters.
	for length, renamed := range map[int]bool{47: true, 48: false} {
		name := strings.Repeat("d", length-len("exam_"))
		meta := metaXML("<dbName>"+random+"</dbName>", "<dbName>"+name+"</dbName>")
		a, _, err := read(t, backup(t, file("meta.xml", meta), file(name+".sql", "x"), wp(name, random)))
		if err != nil {
			t.Fatal(err)
		}
		if has := a.Site.Databases[0].SourceName == name; has != renamed || !renamed && !strings.Contains(notes(a), "too long") {
			t.Errorf("a name of %d: %v %s", length, a.Site.Databases, notes(a))
		}
	}
	// The user has the account's prefix already, or is another database's
	// too: it keeps its name, with the password wp-config.php gives.
	for user, meta := range map[string]string{
		"exam_u":  metaXML("<dbUser>"+random+"</dbUser>", "<dbUser>exam_u</dbUser>"),
		"exam_wp": metaXML(),
	} {
		a, _, err := read(t, backup(t, file("meta.xml", meta), wp(random, user)))
		if err != nil {
			t.Fatal(user, err)
		}
		i := slices.IndexFunc(a.Users, func(u cpsource.DatabaseUser) bool { return u.Name == user })
		if a.Site.Databases[0].Name != "exam_"+random || i < 0 || a.Users[i].Hash != (sitesource.WPConfig{Password: secret}).NativeHash() ||
			a.Users[i].Grants[0].Database != "exam_"+random || !strings.Contains(notes(a), "keeps its name") {
			t.Errorf("%s: %v %+v %s", user, a.Site.Databases, a.Users, notes(a))
		}
	}
}
