package htaccess

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func convertText(t *testing.T, urlPath, text string) *Conversion {
	t.Helper()
	f, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return Convert(f, urlPath)
}

func TestConvertPatterns(t *testing.T) {
	none := Hosts{Kind: HostsNone}
	all := Hosts{Kind: HostsAll}
	cases := []struct {
		name, text string
		want       FolderRule
	}{
		{"deny from all", "Deny from all\n", FolderRule{Hosts: none}},
		{"order allow,deny alone", "Order Allow,Deny\n", FolderRule{Hosts: none}},
		{"order deny,allow deny all", "Order Deny,Allow\nDeny from all\n", FolderRule{Hosts: none}},
		{"allow,deny deny all wins", "Order Allow,Deny\nAllow from all\nDeny from all\n", FolderRule{Hosts: none}},
		{"deny,allow allow all wins", "Order Deny,Allow\nDeny from all\nAllow from all\n", FolderRule{Hosts: all}},
		{"require all denied", "Require all denied\n", FolderRule{Hosts: none}},
		{"require all granted", "Require all granted\n", FolderRule{Hosts: all}},
		{"options -indexes only", "Options -Indexes\n", FolderRule{Hosts: all}},
		{"deny all with listing off", "Options -Indexes\nDeny from all\n", FolderRule{Hosts: none}},
		{"allow only a network", "Order Deny,Allow\nDeny from all\nAllow from 192.0.2.0/24 198.51.100.7\nAllow from 10.1\n",
			FolderRule{Hosts: Hosts{Kind: HostsOnly, Networks: []string{"10.1.0.0/16", "192.0.2.0/24", "198.51.100.7/32"}}}},
		{"allow,deny allow list", "Order Allow,Deny\nAllow from 2001:db8::/32\n",
			FolderRule{Hosts: Hosts{Kind: HostsOnly, Networks: []string{"2001:db8::/32"}}}},
		{"deny a network", "Order Allow,Deny\nAllow from all\nDeny from 203.0.113.0/24\n",
			FolderRule{Hosts: Hosts{Kind: HostsExcept, Networks: []string{"203.0.113.0/24"}}}},
		{"deny,allow deny list", "Deny from 203.0.113.9\n",
			FolderRule{Hosts: Hosts{Kind: HostsExcept, Networks: []string{"203.0.113.9/32"}}}},
		{"require ip", "Require ip 192.0.2.10 192.0.2.0/28\nRequire ip 10\n",
			FolderRule{Hosts: Hosts{Kind: HostsOnly, Networks: []string{"10.0.0.0/8", "192.0.2.0/28", "192.0.2.10/32"}}}},
		{"pair agrees on deny", "<IfModule !mod_authz_core.c>\nOrder Deny,Allow\nDeny from all\n</IfModule>\n<IfModule mod_authz_core.c>\nRequire all denied\n</IfModule>\n", FolderRule{Hosts: none}},
		{"pair by module identifier", "<IfModule !authz_core_module>\nDeny from all\n</IfModule>\n<IfModule authz_core_module>\nRequire all denied\n</IfModule>\n", FolderRule{Hosts: none}},
		{"pair agrees on a network", "<IfModule !mod_authz_core.c>\nOrder Deny,Allow\nDeny from all\nAllow from 192.0.2.0/24\n</IfModule>\n<IfModule mod_authz_core.c>\nRequire ip 192.0.2.0/24\n</IfModule>\n",
			FolderRule{Hosts: Hosts{Kind: HostsOnly, Networks: []string{"192.0.2.0/24"}}}},
		{"password valid-user", "AuthType Basic\nAuthName \"Members only\"\nAuthUserFile /home/u/.htpasswds/public_html/members/passwd\nRequire valid-user\n",
			FolderRule{Hosts: all, Realm: &Realm{Name: "Members only", UserFile: "/home/u/.htpasswds/public_html/members/passwd"}}},
		{"password named users", "AuthType basic\nAuthName Staff\nAuthUserFile /home/u/.htpasswd\nAuthBasicProvider file\nRequire user bob alice\nRequire user bob\n",
			FolderRule{Hosts: all, Realm: &Realm{Name: "Staff", UserFile: "/home/u/.htpasswd", Users: []string{"alice", "bob"}}}},
		{"valid-user covers user", "AuthType Basic\nAuthName Staff\nAuthUserFile /home/u/.htpasswd\nRequire user bob\nRequire valid-user\n",
			FolderRule{Hosts: all, Realm: &Realm{Name: "Staff", UserFile: "/home/u/.htpasswd"}}},
		{"password and a network", "Order Deny,Allow\nDeny from all\nAllow from 192.0.2.0/24\nAuthType Basic\nAuthName Staff\nAuthUserFile /home/u/.htpasswd\nRequire valid-user\n",
			FolderRule{Hosts: Hosts{Kind: HostsOnly, Networks: []string{"192.0.2.0/24"}}, Realm: &Realm{Name: "Staff", UserFile: "/home/u/.htpasswd"}}},
		{"password with deny all", "Deny from all\nAuthType Basic\nAuthName Staff\nAuthUserFile /home/u/.htpasswd\nRequire valid-user\n",
			FolderRule{Hosts: none}},
		{"files allow-list", "Deny from all\n<Files \"style.css\">\nAllow from all\n</Files>\n<FilesMatch \"^(app|admin)\\.js$\">\nAllow from all\n</FilesMatch>\n",
			FolderRule{Hosts: none, Allow: []string{"admin.js", "app.js", "style.css"}}},
		{"files tilde regex", "Require all denied\n<Files ~ \"^logo\\.(png|svg)$\">\nRequire all granted\n</Files>\n",
			FolderRule{Hosts: none, Allow: []string{"logo.png", "logo.svg"}}},
		{"files section without access lines", "Deny from all\n<Files a.css>\n</Files>\n", FolderRule{Hosts: none}},
		{"files fresh compat config opens", "Deny from all\n<Files a.css>\nAllow from 192.0.2.1\n</Files>\n",
			FolderRule{Hosts: none, Allow: []string{"a.css"}}},
		{"comments and case", "# keep out\ndeny FROM ALL\n", FolderRule{Hosts: none}},
		// On 2.4 the Files section's Require does not lift mod_access_compat's
		// Deny from all (Satisfy All), so nothing opens.
		{"files grant under compat deny", "Deny from all\n<IfModule mod_authz_core.c>\n<Files a.css>\nRequire all granted\n</Files>\n</IfModule>\n", FolderRule{Hosts: none}},
		// <Files> sections closing names in a folder not closed to everyone.
		{"files deny in open dir", "<Files wp-config.php>\nOrder Allow,Deny\nDeny from all\n</Files>\n",
			FolderRule{Hosts: all, Deny: &Names{Exact: []string{"wp-config.php"}}}},
		{"files deny pair", "<Files \".user.ini\">\n<IfModule mod_authz_core.c>\n\tRequire all denied\n</IfModule>\n<IfModule !mod_authz_core.c>\n\tOrder deny,allow\n\tDeny from all\n</IfModule>\n</Files>\n",
			FolderRule{Hosts: all, Deny: &Names{Exact: []string{".user.ini"}}}},
		{"filesmatch deny names", "<FilesMatch \"^(wp-config\\.php|readme\\.html)$\">\nRequire all denied\n</FilesMatch>\n<Files xmlrpc.php>\nDeny from all\n</Files>\n",
			FolderRule{Hosts: all, Deny: &Names{Exact: []string{"readme.html", "wp-config.php", "xmlrpc.php"}}}},
		{"filesmatch deny endings", "<FilesMatch \"\\.(sql|bak|log)$\">\nRequire all denied\n</FilesMatch>\n",
			FolderRule{Hosts: all, Deny: &Names{Endings: []string{".bak", ".log", ".sql"}}}},
		{"files tilde deny ending", "<Files ~ \"~$\">\nDeny from all\n</Files>\n", FolderRule{Hosts: all, Deny: &Names{Endings: []string{"~"}}}},
		{"files leading star", "<Files *.php>\ndeny from all\n</Files>\n", FolderRule{Hosts: all, Deny: &Names{Endings: []string{".php"}}}},
		{"files deny under a network rule", "Order Deny,Allow\nDeny from 192.0.2.0/24\n<Files secret.json>\nDeny from all\n</Files>\n",
			FolderRule{Hosts: Hosts{Kind: HostsExcept, Networks: []string{"192.0.2.0/24"}}, Deny: &Names{Exact: []string{"secret.json"}}}},
		// Apache answers 403 before it asks for the password.
		{"files deny under a password", "AuthType Basic\nAuthName Staff\nAuthUserFile /home/u/.htpasswd\nRequire valid-user\n<Files .htpasswd>\nRequire all denied\n</Files>\n",
			FolderRule{Hosts: all, Realm: &Realm{Name: "Staff", UserFile: "/home/u/.htpasswd"}, Deny: &Names{Exact: []string{".htpasswd"}}}},
		// A closed folder closes the names already.
		{"files deny in closed dir", "Deny from all\n<Files x.php>\nDeny from all\n</Files>\n", FolderRule{Hosts: none}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := convertText(t, "/private/", c.text)
			c.want.Path = "/private/"
			if got.Rule == nil {
				t.Fatalf("refused at line %d: %s", got.Line, got.Refused)
			}
			if !reflect.DeepEqual(*got.Rule, c.want) {
				t.Fatalf("got %+v\nwant %+v", *got.Rule, c.want)
			}
		})
	}
}

// TestConvertRefusals lists every ambiguous or unconverted form; each must
// refuse with a reason.
func TestConvertRefusals(t *testing.T) {
	auth := "AuthType Basic\nAuthName Staff\nAuthUserFile /home/u/.htpasswd\n"
	cases := map[string]string{
		"satisfy any":               "Deny from all\nSatisfy Any\n",
		"satisfy all":               "Deny from all\nSatisfy All\n",
		"limit":                     "<Limit GET POST>\nDeny from all\n</Limit>\n",
		"limitexcept":               "<LimitExcept GET>\nRequire all denied\n</LimitExcept>\n",
		"require any":               "<RequireAny>\nRequire ip 192.0.2.1\n</RequireAny>\n",
		"require all container":     "<RequireAll>\nRequire all granted\n</RequireAll>\n",
		"require not":               "Require not ip 192.0.2.1\n",
		"require host":              "Require host example.com\n",
		"require env":               "Require env let_in\n",
		"require expr":              "Require expr %{REMOTE_ADDR} == '1.2.3.4'\n",
		"require group":             auth + "Require group staff\n",
		"require mixed ip user":     auth + "Require ip 192.0.2.1\nRequire valid-user\n",
		"require granted denied":    "Require all granted\nRequire all denied\n",
		"env allow":                 "SetEnvIf User-Agent bot let_in\nOrder Deny,Allow\nDeny from all\nAllow from env=let_in\n",
		"allow env only":            "Order Deny,Allow\nDeny from all\nAllow from env=let_in\n",
		"host name":                 "Deny from all\nAllow from example.com\n",
		"netmask form":              "Deny from all\nAllow from 10.0.0.0/255.0.0.0\n",
		"host bits":                 "Deny from all\nAllow from 10.0.0.1/8\n",
		"zero prefix":               "Deny from all\nAllow from 0.0.0.0/0\n",
		"leading zero":              "Deny from all\nAllow from 010.1\n",
		"both sides lists":          "Order Deny,Allow\nDeny from 10.0.0.0/8\nAllow from 10.1.0.0/16\n",
		"allow,deny both lists":     "Order Allow,Deny\nAllow from 10.0.0.0/8\nDeny from 10.1.0.0/16\n",
		"compat and require lists":  "Deny from all\nAllow from 10.0.0.0/8\n<IfModule mod_authz_core.c>\nRequire ip 10.0.0.0/8\n</IfModule>\n",
		"mutual failure":            "Order Mutual-failure\n",
		"order twice":               "Order Deny,Allow\nOrder Allow,Deny\n",
		"order spaced":              "Order Deny, Allow\n",
		"allow without from":        "Allow all\n",
		"pair disagrees":            "<IfModule !mod_authz_core.c>\nDeny from all\n</IfModule>\n<IfModule mod_authz_core.c>\nRequire all granted\n</IfModule>\n",
		"require ip on 2.2":         "<IfModule mod_authz_core.c>\nRequire all denied\n</IfModule>\nRequire ip 192.0.2.1\n",
		"other ifmodule":            "<IfModule mod_access_compat.c>\nDeny from all\n</IfModule>\n",
		"ifversion":                 "<IfVersion >= 2.4>\nRequire all denied\n</IfVersion>\n",
		"nested files":              "Deny from all\n<Files a.css>\n<Files b.css>\nAllow from all\n</Files>\n</Files>\n",
		"directory in htaccess":     "<Directory /home>\nDeny from all\n</Directory>\n",
		"files wildcard":            "Deny from all\n<Files *.css>\nAllow from all\n</Files>\n",
		"filesmatch suffix":         "Deny from all\n<FilesMatch \"\\.(css|js)$\">\nAllow from all\n</FilesMatch>\n",
		"filesmatch unanchored":     "Deny from all\n<FilesMatch \"^style\\.css\">\nAllow from all\n</FilesMatch>\n",
		"filesmatch star":           "Deny from all\n<FilesMatch \"^a.*\\.css$\">\nAllow from all\n</FilesMatch>\n",
		"filesmatch any char":       "Deny from all\n<FilesMatch \"^a.css$\">\nAllow from all\n</FilesMatch>\n",
		"filesmatch caseless":       "Deny from all\n<FilesMatch \"(?i)^a\\.css$\">\nAllow from all\n</FilesMatch>\n",
		"files php":                 "Deny from all\n<Files index.php>\nAllow from all\n</Files>\n",
		"files no suffix":           "Deny from all\n<Files README>\nAllow from all\n</Files>\n",
		"files open in open dir":    "<Files a.css>\nAllow from all\n</Files>\n",
		"files allow then deny":     "Deny from all\n<Files a.css>\nAllow from all\n</Files>\n<Files a.css>\nDeny from all\n</Files>\n",
		"deny some clients":         "<Files xmlrpc.php>\nOrder Deny,Allow\nDeny from all\nAllow from 192.0.2.1\n</Files>\n",
		"deny unanchored":           "<FilesMatch \"wp-config\">\nRequire all denied\n</FilesMatch>\n",
		"deny prefix":               "<FilesMatch \"^wp-config\">\nRequire all denied\n</FilesMatch>\n",
		"deny caseless":             "<FilesMatch \"(?i)\\.sql$\">\nRequire all denied\n</FilesMatch>\n",
		"deny star inside":          "<Files \"wp-*.php\">\nDeny from all\n</Files>\n",
		"deny every name":           "<Files \"*\">\nDeny from all\n</Files>\n",
		"deny endless pattern":      "<FilesMatch \"\\.(php|inc).*$\">\nRequire all denied\n</FilesMatch>\n",
		"deny empty ending":         "<FilesMatch \"(\\.sql)?$\">\nRequire all denied\n</FilesMatch>\n",
		"deny odd name":             "<Files \"a+b.php\">\nDeny from all\n</Files>\n",
		"deny with rewrite inside":  "<Files x.php>\nDeny from all\nRewriteRule ^ - [F]\n</Files>\n",
		"deny and folder rewrite":   "RewriteEngine On\nRewriteRule ^x$ /y [L]\nOrder Deny,Allow\nDeny from 192.0.2.1\n<Files a.php>\nDeny from all\n</Files>\n",
		"deny other ifmodule":       "<Files x.php>\n<IfModule mod_litespeed.c>\nOrder allow,deny\nDeny from all\n</IfModule>\n</Files>\n",
		"files in password dir":     auth + "Require valid-user\n<Files a.css>\nRequire all granted\n</Files>\n",
		"files partial open":        "Deny from all\n<Files a.css>\nOrder Deny,Allow\nDeny from all\nAllow from 192.0.2.1\n</Files>\n",
		"password in files":         "Deny from all\n<Files a.css>\nAuthType Basic\n</Files>\n",
		"auth without require":      auth + "Require all granted\n",
		"require user without auth": "Require valid-user\n",
		"authtype digest":           "AuthType Digest\nAuthName Staff\nAuthUserFile /home/u/.htdigest\nRequire valid-user\n",
		"relative user file":        "AuthType Basic\nAuthName Staff\nAuthUserFile .htpasswd\nRequire valid-user\n",
		"dbm provider":              auth + "AuthBasicProvider dbm\nRequire valid-user\n",
		"group file":                auth + "AuthGroupFile /home/u/.htgroup\nRequire valid-user\n",
		"authname quote":            "AuthType Basic\nAuthName 'it\"s'\nAuthUserFile /home/u/.htpasswd\nRequire valid-user\n",
		"authname brace":            "AuthType Basic\nAuthName \"a{b}\"\nAuthUserFile /home/u/.htpasswd\nRequire valid-user\n",
		"authmerging":               "AuthMerging And\nRequire all denied\n",
		"rewrite with deny":         "RewriteEngine On\nRewriteRule ^x$ /y [L]\nDeny from all\n",
		"header with deny":          "Header set X-A b\nDeny from all\n",
		"options indexes on":        "Options +Indexes\nDeny from all\n",
		"options execcgi":           "Options -ExecCGI\nDeny from all\n",
		"redirect 403":              "Redirect 403 /private/\n",
		"malformed":                 "<IfModule mod_authz_core.c>\nRequire all denied\n",
		"user name odd":             auth + "Require user b\\ob\n",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			got := convertText(t, "/private/", text)
			if got.Rule != nil || got.Refused == "" {
				t.Fatalf("converted: %+v", got.Rule)
			}
		})
	}
}

// The .htaccess of the Akismet plugin as WordPress 7.1.5 ships it
// (https://downloads.wordpress.org/release/wordpress-7.1.5.zip, sha1
// d7d004a092a4e8f2b28dc8f4089a11fea9a38807, the current release on
// 2026-11-24; wp-content/plugins/akismet/.htaccess, Akismet 5.7.2).
const akismetSHA256 = "63553e7f320285fe2417cdb00664a136958d70baa07d7325e86f0847f11dd17c"

func akismetHtaccess(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/akismet-5.7.2.htaccess")
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != akismetSHA256 {
		t.Fatalf("testdata/akismet-5.7.2.htaccess is not the pinned file")
	}
	return data
}

func TestConvertAkismet(t *testing.T) {
	r := ClassifyFile("wp-content/plugins/akismet/.htaccess", "/wp-content/plugins/akismet/", akismetHtaccess(t))
	if !convertible(r) || r.Conversion == nil || r.Conversion.Rule == nil {
		t.Fatalf("not converted: verdict %s causes %v conversion %+v", r.Verdict, r.Causes, r.Conversion)
	}
	want := FolderRule{Path: "/wp-content/plugins/akismet/", Hosts: Hosts{Kind: HostsNone}, Allow: []string{
		"akismet-activation-banner-elements.png", "akismet-admin-rtl.css", "akismet-admin.css", "akismet-admin.js",
		"akismet-frontend.js", "akismet-refresh-logo.svg", "akismet-refresh-logo@2x.png", "akismet-rtl.css",
		"akismet.css", "akismet.js", "arrow-left.svg", "copy.svg", "form.js", "inter.css", "logo-a-2x.png",
	}}
	if !reflect.DeepEqual(*r.Conversion.Rule, want) {
		t.Fatalf("got %+v\nwant %+v", *r.Conversion.Rule, want)
	}
}

func siteOf(files map[string]string) SiteResult {
	site := SiteResult{Name: ".", Files: []FileResult{}}
	for path, text := range files {
		dir := strings.TrimSuffix(strings.TrimSuffix(path, ".htaccess"), "/")
		urlPath := "/"
		if dir != "" {
			urlPath = "/" + dir + "/"
		}
		site.Files = append(site.Files, ClassifyFile(path, urlPath, []byte(text)))
	}
	finishSite(&site)
	return site
}

// LiteSpeed Cache 7.9.3's wp-content/plugins/litespeed-cache/data/.htaccess,
// which every WordPress site the New website wizard makes carries.
const liteSpeedCacheData = "Order Deny,Allow\nDeny from All\n\n<IfModule LiteSpeed>\nRewriteEngine on\nRewriteRule .* - [F,L]\n</IfModule>\n"

// TestForbiddingRewriteInAClosedFolder: rewrite lines that can only refuse
// a request sit beside a rule that closes the folder to everyone, since the
// closed folder answers 403 to every request anyway. Rewrite lines that
// could do anything else, or a folder open to anyone, still refuse.
func TestForbiddingRewriteInAClosedFolder(t *testing.T) {
	// Rewrite lines count as lines OpenLiteSpeed applies only in a whole
	// site's scan, so each case is one.
	for name, text := range map[string]string{
		"litespeed cache data": liteSpeedCacheData,
		"require denied":       "Require all denied\nRewriteEngine On\nRewriteCond %{REQUEST_URI} !\\.txt$\nRewriteRule ^ - [forbidden]\n",
	} {
		got := ConvertSite(siteOf(map[string]string{"a/.htaccess": text}))
		if !got.Native || len(got.Refused) != 0 || len(got.Rules) != 1 || got.Rules[0].Hosts.Kind != HostsNone || got.Rules[0].Realm != nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for name, text := range map[string]string{
		"forbid beside an open network": "Order Deny,Allow\nDeny from all\nAllow from 192.0.2.1\nRewriteEngine on\nRewriteRule .* - [F,L]\n",
		"forbid and a rewrite":          "Deny from all\nRewriteEngine on\nRewriteRule .* - [F,L]\nRewriteRule ^a$ /b [L]\n",
		"forbid beside opened names":    "Deny from all\n<Files a.css>\nAllow from all\n</Files>\nRewriteEngine on\nRewriteRule .* - [F]\n",
		"a substitution":                "Deny from all\nRewriteEngine on\nRewriteRule .* /x [F]\n",
		"a redirect flag":               "Deny from all\nRewriteEngine on\nRewriteRule .* - [R=403]\n",
		"rewrite base":                  "Deny from all\nRewriteEngine on\nRewriteBase /x/\nRewriteRule .* - [F]\n",
		"password folder":               "AuthType Basic\nAuthName Staff\nAuthUserFile /home/u/.htpasswd\nRequire valid-user\nRewriteEngine on\nRewriteRule .* - [F]\n",
	} {
		if got := ConvertSite(siteOf(map[string]string{"a/.htaccess": text})); len(got.Refused) == 0 {
			t.Errorf("%s: converted %+v", name, got.Rules)
		}
	}
	got := ConvertSite(siteOf(map[string]string{".htaccess": wordpressBlock, "wp-content/plugins/litespeed-cache/data/.htaccess": liteSpeedCacheData}))
	if !got.Native || len(got.Refused) != 0 || len(got.Rules) != 1 || got.Rules[0].Path != "/wp-content/plugins/litespeed-cache/data/" || got.Rules[0].Hosts.Kind != HostsNone {
		t.Fatalf("a WordPress site with LiteSpeed Cache: %+v", got)
	}
}

func TestConvertSite(t *testing.T) {
	wordpress := wordpressBlock
	akismet := string(akismetHtaccess(t))
	password := "AuthType Basic\nAuthName Staff\nAuthUserFile /home/u/.htpasswd\nRequire valid-user\n"
	t.Run("wordpress with akismet and a password folder", func(t *testing.T) {
		got := ConvertSite(siteOf(map[string]string{".htaccess": wordpress, "wp-content/plugins/akismet/.htaccess": akismet, "members/.htaccess": password, "logs/.htaccess": "Options -Indexes\n"}))
		if !got.Native || len(got.Rules) != 2 || got.Rules[0].Path != "/members/" || got.Rules[1].Path != "/wp-content/plugins/akismet/" {
			t.Fatalf("%+v", got)
		}
	})
	refused := map[string]map[string]string{
		"root rule":           {".htaccess": "Deny from all\n"},
		"nested htaccess":     {"members/.htaccess": password, "members/sub/.htaccess": "RewriteEngine On\n"},
		"nested rule":         {"a/.htaccess": "Deny from all\n", "a/b/.htaccess": password},
		"unknown":             {"a/.htaccess": "Deny from all\nFoo bar\n"},
		"convertible headers": {"a/.htaccess": "Header set X-A b\n"},
		"refused conversion":  {"a/.htaccess": "Satisfy Any\n"},
	}
	for name, files := range refused {
		t.Run(name, func(t *testing.T) {
			got := ConvertSite(siteOf(files))
			if got.Native || len(got.Refused) == 0 || len(got.Rules) != 0 {
				t.Fatalf("%+v", got)
			}
		})
	}
	t.Run("open rule does not shadow", func(t *testing.T) {
		got := ConvertSite(siteOf(map[string]string{"a/.htaccess": "Options -Indexes\n", "a/b/.htaccess": "RewriteEngine On\n"}))
		if !got.Native || len(got.Rules) != 0 {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("verdict without a file", func(t *testing.T) {
		if got := ConvertSite(SiteResult{Verdict: VerdictCompat, Causes: []string{CauseAccessControl}}); got.Native {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("rule names its file", func(t *testing.T) {
		got := ConvertSite(siteOf(map[string]string{"a/.htaccess": "Deny from all\n"}))
		if !got.Native || len(got.Rules) != 1 || got.Rules[0].File != "a/.htaccess" {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("site causes", func(t *testing.T) {
		site := siteOf(map[string]string{"a/.htaccess": "Deny from all\n"})
		site.SymlinkedDirs = []string{"x"}
		finishSite(&site)
		if got := ConvertSite(site); got.Native {
			t.Fatalf("%+v", got)
		}
	})
}

func TestNormalizeUserFile(t *testing.T) {
	apr1 := "$apr1$x1Y2z3$abcdefghijklmnopqrstuv"
	sha := "{SHA}W6ph5Mm5Pz8GgiULbPgzG37mj9g="
	bcrypt := "$2y$05$" + strings.Repeat("a", 53)
	bcryptB := "$2b$12$" + strings.Repeat("b", 53)
	in := "# users\n\nalice:" + apr1 + "\r\nbob:" + sha + "\ncarol:" + bcrypt + "\ndave:" + bcryptB + "\n"
	out, users, err := NormalizeUserFile([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := "alice:" + apr1 + "\nbob:" + sha + "\ncarol:" + bcrypt + "\ndave:" + bcryptB + "\n"
	if string(out) != want || !reflect.DeepEqual(users, []string{"alice", "bob", "carol", "dave"}) {
		t.Fatalf("%q %v", out, users)
	}
	// Formats OpenLiteSpeed 1.9.4 compares as plain text first: the stored
	// text would sign in, so they refuse, naming the user.
	for name, hash := range map[string]string{
		"des crypt":    "kF2EDBE2Ux8sQ",
		"md5 crypt":    "$1$saltsalt$" + strings.Repeat("c", 22),
		"sha256 crypt": "$5$saltsalt$" + strings.Repeat("d", 43),
		"sha512 crypt": "$6$rounds=5000$saltsalt$" + strings.Repeat("e", 86),
		"bcrypt 2a":    "$2a$05$" + strings.Repeat("a", 53),
	} {
		_, _, err := NormalizeUserFile([]byte("alice:" + apr1 + "\nfrank:" + hash + "\n"))
		var bad *UserFileError
		if !errors.As(err, &bad) || bad.User != "frank" || bad.Line != 2 || !strings.Contains(bad.Reason, "older format") {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]string{
		"plain text":   "alice:secret\n",
		"bcrypt cost":  "alice:$2y$03$" + strings.Repeat("a", 53) + "\n",
		"third field":  "alice:" + apr1 + ":staff\n",
		"space":        "alice: " + apr1 + "\n",
		"twice":        "alice:" + apr1 + "\nalice:" + sha + "\n",
		"user name":    "al ice:" + apr1 + "\n",
		"no colon":     "alice\n",
		"empty":        "# none\n",
		"not text":     "alice:\xff\n",
		"empty hash":   "alice:\n",
		"short sha512": "alice:$6$salt$abc\n",
	}
	for name, text := range bad {
		t.Run(name, func(t *testing.T) {
			if _, _, err := NormalizeUserFile([]byte(text)); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	if _, _, err := NormalizeUserFile([]byte(strings.Repeat("#", MaxUserFileBytes+1))); err == nil {
		t.Fatal("accepted an oversize file")
	}
}

// FuzzConvert feeds arbitrary .htaccess text through the classifier and the
// converter. It must not panic, and every rule it produces must hold only
// values the renderer can write: a valid folder path, canonical networks,
// static allow-list names, a printable realm name and an absolute user file.
func FuzzConvert(f *testing.F) {
	f.Add([]byte("Deny from all\n"), "/a/")
	f.Add([]byte("Require ip 192.0.2.0/24\n"), "/a/b/")
	f.Add([]byte("AuthType Basic\nAuthName x\nAuthUserFile /h\nRequire user a b\n"), "/p/")
	f.Add([]byte("Deny from all\n<FilesMatch \"^(a|b(-c)?)\\.css$\">\nAllow from all\n</FilesMatch>\n"), "/w/")
	f.Add([]byte("<IfModule !mod_authz_core.c>\nDeny from all\n</IfModule>\n<IfModule mod_authz_core.c>\nRequire all denied\n</IfModule>\n"), "/z/")
	f.Add([]byte("Order Allow,Deny\nAllow from 10.1 192.0.2.0/24\nDeny from 10.1.2.3\n"), "/o/")
	f.Add([]byte("Order Deny,Allow\nDeny from all\nAllow from 2001:db8::/32 198.51.100.7\n"), "/o/")
	f.Add([]byte("Allow from all\nDeny from 203.0.113.0/24\nRequire ip 10\n"), "/o/")
	f.Add([]byte("Order Allow,Deny\nDeny from all\nOptions -Indexes\n"), "/o/")
	f.Add([]byte("<files wp-config.php>\norder allow,deny\ndeny from all\n</files>\n"), "/")
	f.Add([]byte("<FilesMatch \"\\.(sql|ba(k|ck))$\">\nRequire all denied\n</FilesMatch>\n<Files *~>\nDeny from all\n</Files>\n"), "/w/")
	f.Add([]byte("<FilesMatch \"^(readme|license)\\.(html|txt)$\">\nRequire all denied\n</FilesMatch>\n"), "/")
	f.Fuzz(func(t *testing.T, data []byte, urlPath string) {
		if len(data) > 4096 {
			return
		}
		r := ClassifyFile(".htaccess", urlPath, data)
		if !convertible(r) {
			if r.Conversion != nil {
				t.Fatal("conversion for a file that is not compat for access control alone")
			}
			return
		}
		c := r.Conversion
		if c == nil || (c.Rule == nil) == (c.Refused == "") {
			t.Fatalf("conversion must be a rule or a refusal: %+v", c)
		}
		if c.Rule == nil {
			return
		}
		rule := c.Rule
		if (!validRulePath(rule.Path) && (rule.Path != "/" || rule.Folder())) || rule.Path != urlPath {
			t.Fatalf("path %q", rule.Path)
		}
		if rule.Deny != nil {
			if len(rule.Deny.Exact)+len(rule.Deny.Endings) == 0 || len(rule.Deny.Exact)+len(rule.Deny.Endings) > MaxRuleNames || len(rule.Allow) > 0 {
				t.Fatalf("deny %+v", rule)
			}
			for _, name := range append(slices.Clone(rule.Deny.Exact), rule.Deny.Endings...) {
				if !denyName(name) {
					t.Fatalf("deny name %q", name)
				}
			}
		}
		switch rule.Hosts.Kind {
		case HostsAll, HostsNone:
			if len(rule.Hosts.Networks) != 0 {
				t.Fatalf("networks on %s", rule.Hosts.Kind)
			}
		case HostsOnly, HostsExcept:
			if len(rule.Hosts.Networks) == 0 || len(rule.Hosts.Networks) > MaxRuleNetworks {
				t.Fatalf("networks %v", rule.Hosts.Networks)
			}
			for _, n := range rule.Hosts.Networks {
				p, ok := parseApacheNet(n)
				if !ok || p.String() != n {
					t.Fatalf("network %q", n)
				}
			}
		default:
			t.Fatalf("kind %q", rule.Hosts.Kind)
		}
		if len(rule.Allow) > 0 && (rule.Hosts.Kind != HostsNone || rule.Realm != nil) {
			t.Fatal("allow-list outside a folder closed to everyone")
		}
		for _, name := range rule.Allow {
			if !allowName(name) {
				t.Fatalf("allow name %q", name)
			}
		}
		if rule.Realm != nil {
			if !realmNamePattern.MatchString(rule.Realm.Name) || !strings.HasPrefix(rule.Realm.UserFile, "/") {
				t.Fatalf("realm %+v", rule.Realm)
			}
			for _, u := range rule.Realm.Users {
				if !realmUserPattern.MatchString(u) {
					t.Fatalf("user %q", u)
				}
			}
		}
		// Fail closed: a file whose text says nothing that closes the folder
		// cannot come out closed, and a closing word cannot come out open.
		lower := strings.ToLower(string(data))
		closes := strings.Contains(lower, "deny") || strings.Contains(lower, "require") || strings.Contains(lower, "order")
		if !rule.Open() && !closes {
			t.Fatalf("closed rule from text without deny, order or require: %q", data)
		}
		// Never more open than Apache: an independent model of Apache's
		// access check (oracle_test.go) is asked for sample clients, and one
		// of its <Files> handling for sample names.
		checkOracle(t, data, rule)
		checkNamesOracle(t, data, rule)
	})
}

func FuzzNormalizeUserFile(f *testing.F) {
	f.Add([]byte("alice:$apr1$x1Y2z3$abcdefghijklmnopqrstuv\n"))
	f.Add([]byte("bob:secret\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		out, users, err := NormalizeUserFile(data)
		if err != nil {
			return
		}
		again, users2, err := NormalizeUserFile(out)
		if err != nil || string(again) != string(out) || !reflect.DeepEqual(users, users2) {
			t.Fatalf("not stable: %q", out)
		}
		for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
			if strings.Count(line, ":") != 1 || strings.ContainsAny(line, " \t\r#") {
				t.Fatalf("line %q", line)
			}
		}
	})
}

// TestRewriteIntoProtectedFolders: a rewrite whose result is a URL path is
// checked again by OpenLiteSpeed in the target's context, so a site keeps
// its converted folders; one whose result the request or a file path could
// choose refuses the site, because OpenLiteSpeed would look it up by file
// location and skip the folder's regex context.
func TestRewriteIntoProtectedFolders(t *testing.T) {
	closed := "Deny from all\n"
	ok := map[string]string{
		"wordpress":          wordpressBlock,
		"url path":           "RewriteEngine On\nRewriteRule ^pub/(.*)$ /private/$1 [L]\n",
		"relative url path":  "RewriteEngine On\nRewriteRule ^pub/(.*)$ private/$1 [L]\n",
		"external redirect":  "RewriteEngine On\nRewriteRule ^(.*)$ https://example.com/$1 [R=301,L]\n",
		"flag redirect":      "RewriteEngine On\nRewriteRule ^old/(.*)$ /$1 [R,L]\n",
		"no substitution":    "RewriteEngine On\nRewriteRule \\.bak$ - [F,L]\n",
		"base equals folder": "RewriteEngine On\nRewriteBase /\nRewriteRule . /index.php [L]\n",
	}
	for name, root := range ok {
		t.Run("keeps "+name, func(t *testing.T) {
			if got := ConvertSite(siteOf(map[string]string{".htaccess": root, "private/.htaccess": closed})); !got.Native || len(got.Rules) != 1 {
				t.Fatalf("%+v", got)
			}
		})
	}
	refused := map[string]string{
		"back-reference":      "RewriteEngine On\nRewriteRule ^go/(.*)$ /$1 [L]\n",
		"bare back-reference": "RewriteEngine On\nRewriteRule ^go/(.*)$ $1 [L]\n",
		"variable":            "RewriteEngine On\nRewriteRule ^go$ %{REQUEST_URI} [L]\n",
		"server variable":     "RewriteEngine On\nRewriteRule ^go$ %{DOCUMENT_ROOT}/private/x [L]\n",
		"file path":           "RewriteEngine On\nRewriteRule ^go$ /home/u/public_html/private/x [L]\n",
		"relative home":       "RewriteEngine On\nRewriteRule ^go$ home/u/public_html/private/x [L]\n",
		"variable in part":    "RewriteEngine On\nRewriteRule ^go/(.*)$ /ho$1/x [L]\n",
		"rewrite base home":   "RewriteEngine On\nRewriteBase /home/u/public_html/\nRewriteRule ^go$ private/x [L]\n",
	}
	for name, root := range refused {
		t.Run("refuses "+name, func(t *testing.T) {
			got := ConvertSite(siteOf(map[string]string{".htaccess": root, "private/.htaccess": closed}))
			rewrite := slices.ContainsFunc(got.Refused, func(r FileRefusal) bool {
				return r.File == ".htaccess" && r.Line > 0 && strings.Contains(r.Reason, "rewrite rule")
			})
			if got.Native || !rewrite {
				t.Fatalf("%+v", got)
			}
			// Without a converted folder the rule is not this check's concern.
			alone := ConvertSite(siteOf(map[string]string{".htaccess": root}))
			if slices.ContainsFunc(alone.Refused, func(r FileRefusal) bool { return strings.Contains(r.Reason, "rewrite rule") }) {
				t.Fatalf("a site without folders: %+v", alone)
			}
		})
	}
}

// liveFiles is a WordPress site's scan: the root .htaccess, Akismet's, and
// extra files by path.
func liveFiles(t *testing.T, extra map[string]string) SiteResult {
	t.Helper()
	files := map[string]string{
		".htaccess":                            wordpressBlock,
		"wp-content/plugins/akismet/.htaccess": string(akismetHtaccess(t)),
	}
	for path, text := range extra {
		files[path] = text
	}
	return siteOf(files)
}

func rulePaths(rules []FolderRule) []string {
	out := []string{}
	for _, r := range rules {
		out = append(out, r.Path)
	}
	return out
}

// refusedFiles lists the files refusals name, each once, sorted.
func refusedFiles(refused []FileRefusal) []string {
	out := []string{}
	for _, r := range refused {
		if !slices.Contains(out, r.File) {
			out = append(out, r.File)
		}
	}
	slices.Sort(out)
	return out
}

// TestLiveRulesTakeWhatConverts: a website already on this server gets the
// rules of every .htaccess that converts, the same rules a move gives, each
// naming its file.
func TestLiveRulesTakeWhatConverts(t *testing.T) {
	extra := map[string]string{"wp-content/plugins/litespeed-cache/data/.htaccess": liteSpeedCacheData}
	got := LiveRules(liveFiles(t, extra))
	if len(got.Refused) != 0 {
		t.Fatalf("refused %+v", got.Refused)
	}
	if paths := rulePaths(got.Rules); !slices.Equal(paths, []string{"/wp-content/plugins/akismet/", "/wp-content/plugins/litespeed-cache/data/"}) {
		t.Fatalf("rules %v", paths)
	}
	if r := got.Rules[0]; r.File != "wp-content/plugins/akismet/.htaccess" || r.Hosts.Kind != HostsNone || !slices.Contains(r.Allow, "form.js") {
		t.Fatalf("akismet %+v", r)
	}
	if moved := ConvertSite(liveFiles(t, extra)); !moved.Native || !reflect.DeepEqual(moved.Rules, got.Rules) {
		t.Fatalf("move %+v\nlive %+v", moved.Rules, got.Rules)
	}
	// Without any access rule there is nothing to apply or report.
	if got := LiveRules(siteOf(map[string]string{".htaccess": wordpressBlock})); len(got.Rules) != 0 || len(got.Refused) != 0 || got.Rules == nil {
		t.Fatalf("%+v", got)
	}
}

// TestLiveRulesKeepTheRestWhenOneFileRefuses: a move refuses the whole site
// for one file; a live site keeps the other files' rules, and that file
// keeps what OpenLiteSpeed does with it today. Only a file whose access
// rules stay unapplied, or that could not be read, is reported.
func TestLiveRulesKeepTheRestWhenOneFileRefuses(t *testing.T) {
	site := liveFiles(t, map[string]string{
		// Access rules beside a directive the panel does not know.
		"wp-content/plugins/odd/.htaccess": "Deny from all\nFrobnicate on\n",
		// No access rule: OpenLiteSpeed does the same with it before and
		// after, so there is nothing to report.
		"wp-content/plugins/plain/.htaccess": "Frobnicate on\n",
		// Too large to read.
		"wp-content/plugins/big/.htaccess": strings.Repeat("# padding\n", MaxFileBytes/10+1),
	})
	if moved := ConvertSite(site); moved.Native || len(moved.Rules) != 0 {
		t.Fatalf("a move takes such a site: %+v", moved)
	}
	got := LiveRules(site)
	if paths := rulePaths(got.Rules); !slices.Equal(paths, []string{"/wp-content/plugins/akismet/"}) {
		t.Fatalf("rules %v", paths)
	}
	if files := refusedFiles(got.Refused); !slices.Equal(files, []string{"wp-content/plugins/big/.htaccess", "wp-content/plugins/odd/.htaccess"}) {
		t.Fatalf("refused %v: %+v", files, got.Refused)
	}
	for _, r := range got.Refused {
		if r.Reason == "" {
			t.Fatalf("no reason: %+v", r)
		}
	}
}

// TestLiveRulesLeaveOutPasswords: a password folder's user file is the
// tenant's and changes without any .htaccess changing, so a live site does
// not take it: the folder keeps today's behaviour and is reported.
func TestLiveRulesLeaveOutPasswords(t *testing.T) {
	got := LiveRules(liveFiles(t, map[string]string{
		"members/.htaccess": "AuthType Basic\nAuthName \"Members\"\nAuthUserFile /home/u/.htpasswd\nRequire valid-user\n",
	}))
	if paths := rulePaths(got.Rules); !slices.Equal(paths, []string{"/wp-content/plugins/akismet/"}) {
		t.Fatalf("rules %v", paths)
	}
	if len(got.Refused) != 1 || got.Refused[0].File != "members/.htaccess" || got.Refused[0].Line == 0 || !strings.Contains(got.Refused[0].Reason, "password") {
		t.Fatalf("refused %+v", got.Refused)
	}
}

// TestLiveRulesLeaveAFolderAboveAnotherHtaccess: a converted folder turns
// rewriting off below it, which would change what the .htaccess below it
// does, so the folder keeps today's behaviour too, and is reported.
func TestLiveRulesLeaveAFolderAboveAnotherHtaccess(t *testing.T) {
	got := LiveRules(liveFiles(t, map[string]string{
		"private/.htaccess":     "Deny from all\n",
		"private/pub/.htaccess": "RewriteEngine On\nRewriteRule ^x$ y [L]\n",
	}))
	if paths := rulePaths(got.Rules); !slices.Equal(paths, []string{"/wp-content/plugins/akismet/"}) {
		t.Fatalf("rules %v", paths)
	}
	if files := refusedFiles(got.Refused); !slices.Equal(files, []string{"private/.htaccess"}) {
		t.Fatalf("refused %+v", got.Refused)
	}
}

// TestLiveRulesWhenTheScanStopped: what the check read still applies; the
// part it did not read is reported.
func TestLiveRulesWhenTheScanStopped(t *testing.T) {
	site := liveFiles(t, nil)
	site.Truncated = true
	finishSite(&site)
	got := LiveRules(site)
	if paths := rulePaths(got.Rules); !slices.Equal(paths, []string{"/wp-content/plugins/akismet/"}) {
		t.Fatalf("rules %v", paths)
	}
	if len(got.Refused) != 1 || got.Refused[0].File != "" || got.Refused[0].Cause != CauseScanTruncated {
		t.Fatalf("refused %+v", got.Refused)
	}
}

// TestLiveRulesAreBounded: hostile files cost a bounded answer. Rules past
// what one site can carry, and a name list past a rule's bound, are
// reported instead; so many refused files are cut at MaxLiveRefused.
func TestLiveRulesAreBounded(t *testing.T) {
	files := map[string]string{}
	for i := range MaxLiveRules + 5 {
		files[fmt.Sprintf("p%02d/.htaccess", i)] = "Deny from all\n"
	}
	var names []string
	for i := range MaxRuleNames + 1 {
		names = append(names, fmt.Sprintf("n%d\\.txt", i))
	}
	files["q/.htaccess"] = "<FilesMatch \"^(" + strings.Join(names, "|") + ")$\">\nRequire all denied\n</FilesMatch>\n"
	got := LiveRules(siteOf(files))
	if len(got.Rules) != MaxLiveRules {
		t.Fatalf("%d rules", len(got.Rules))
	}
	refused := refusedFiles(got.Refused)
	if len(refused) != 6 || !slices.Contains(refused, "q/.htaccess") || !slices.Contains(refused, fmt.Sprintf("p%02d/.htaccess", MaxLiveRules+4)) {
		t.Fatalf("refused %v", refused)
	}
	flood := map[string]string{}
	for i := range MaxLiveRefused + 10 {
		flood[fmt.Sprintf("r%03d/.htaccess", i)] = "Deny from all\nFrobnicate on\n"
	}
	if got := LiveRules(siteOf(flood)); len(got.Refused) != MaxLiveRefused || len(got.Rules) != 0 {
		t.Fatalf("%d refusals, %d rules", len(got.Refused), len(got.Rules))
	}
}

// The root .htaccess's carried PHP lines stand in RootLines too, each with
// its <IfModule> sections, so a move from another server can judge them
// as its old Apache read them; the folders' stay in FolderLines, and
// PHPSettings, which ConvertSite and a move from cPanel carry, is as
// before: the later line wins. A site that is not Native carries none.
func TestConvertSiteKeepsTheRootPHPLines(t *testing.T) {
	root := "php_value max_input_vars 3001\n<IfModule mod_php7.c>\n  php_value max_input_vars 3002\n</IfModule>\nphp_flag display_errors on\nphp_value foo_bar 1\n"
	got := ConvertSite(siteOf(map[string]string{".htaccess": strings.Replace(root, "php_value foo_bar 1\n", "", 1), "sub/.htaccess": "php_value memory_limit 64M\n"}))
	want := []FolderPHPLine{
		{Path: "/", File: ".htaccess", Line: 1, Directive: "php_value", Name: "max_input_vars", Value: "3001"},
		{Path: "/", File: ".htaccess", Line: 3, Directive: "php_value", Name: "max_input_vars", Value: "3002", Modules: []string{"mod_php7.c"}},
		{Path: "/", File: ".htaccess", Line: 5, Directive: "php_flag", Name: "display_errors", Value: "on"},
	}
	if !got.Native || !reflect.DeepEqual(got.RootLines, want) {
		t.Fatalf("root lines\n%+v\nwant\n%+v", got.RootLines, want)
	}
	if len(got.FolderLines) != 1 || got.FolderLines[0].Path != "/sub/" {
		t.Errorf("folder lines %+v", got.FolderLines)
	}
	if s := got.PHPSettings; len(s) != 2 || s[0].Value != "3002" || s[0].Line != 3 || s[1].Name != "display_errors" {
		t.Errorf("settings %+v", s)
	}
	if got := ConvertSite(siteOf(map[string]string{".htaccess": root})); got.Native || got.RootLines != nil || got.PHPSettings != nil {
		t.Errorf("not Native: %+v", got)
	}
}
