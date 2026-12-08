package sitesource

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

// nginxDump is nginx -T on a plain nginx server: the main file with its
// default server, a WordPress site with its http-to-https block, a site
// that proxies to an application, and a stock include.
const nginxDump = `nginx: the configuration file /etc/nginx/nginx.conf syntax is ok
# configuration file /etc/nginx/nginx.conf:
user nginx;
events { worker_connections 1024; }
http {
    include /etc/nginx/mime.types;
    include /etc/nginx/conf.d/*.conf;
    server {
        listen 80 default_server;
        server_name _;
        root /usr/share/nginx/html;
    }
}

# configuration file /etc/nginx/mime.types:
types {
    text/html html htm;
}

# configuration file /etc/nginx/conf.d/blog.conf:
server {
    listen 80;
    server_name www.blog.example.com blog.example.com;
    return 301 https://$host$request_uri;
}
server {
    listen 443 ssl;
    server_name blog.example.com www.blog.example.com;
    root /var/www/blog/;
    index index.php;
    ssl_certificate /etc/letsencrypt/live/blog.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/blog.example.com/privkey.pem;
    location / {
        try_files $uri $uri/ /index.php?$args;
    }
    location ~ \.php$ {
        fastcgi_pass unix:/run/php-fpm/www.sock;
        include fastcgi_params;
    }
    location /private/ {
        deny all;
    }
    location = /old-page {
        return 301 https://blog.example.com/new-page;
    }
}

# configuration file /etc/nginx/conf.d/app.conf:
server {
    listen 80;
    server_name app.example.com;
    location / {
        proxy_pass http://127.0.0.1:3000;
    }
}
`

func dumpSites(t *testing.T) []ServerSite {
	t.Helper()
	files, err := ParseNginxDump([]byte(nginxDump))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 4 || files[2].Name != "/etc/nginx/conf.d/blog.conf" {
		t.Fatalf("files = %d", len(files))
	}
	return ServerSites(files, nil, nil)
}

func TestNginxDumpGivesOneSitePerDomain(t *testing.T) {
	sites := dumpSites(t)
	if len(sites) != 2 || sites[0].Domain != "app.example.com" || sites[1].Domain != "blog.example.com" {
		t.Fatalf("sites = %+v", sites)
	}
	blog := sites[1]
	if !blog.WWW || len(blog.Aliases) != 0 || blog.DocRoot != "/var/www/blog" || blog.Where != "/etc/nginx/conf.d/blog.conf line 6" || blog.Server != "nginx" {
		t.Fatalf("blog = %+v", blog)
	}
	if !blog.Movable() || blog.TLS == nil || blog.TLS.Key != "/etc/letsencrypt/live/blog.example.com/privkey.pem" || blog.PHPPass != "unix:/run/php-fpm/www.sock" {
		t.Fatalf("blog = %+v", blog)
	}
	if !strings.Contains(items(blog.Notes), "sent every http request to https") {
		t.Fatalf("the https block's note is missing: %s", items(blog.Notes))
	}
	root := blog.Htaccess[""]
	for _, want := range []string{"# Moved by Sifruno from nginx: /etc/nginx/conf.d/blog.conf line 6\n", "RedirectMatch 301 ^/old-page$ https://blog.example.com/new-page\n", "RewriteRule ^ /index.php [L]\n"} {
		if !strings.Contains(root, want) {
			t.Errorf("root .htaccess lacks %q:\n%s", want, root)
		}
	}
	if !strings.HasSuffix(blog.Htaccess["private"], "\nRequire all denied\n") || len(blog.Htaccess) != 2 {
		t.Fatalf("htaccess files = %v", blog.Htaccess)
	}
	app := sites[0]
	if app.Movable() || app.DocRoot != "" || !strings.Contains(items(app.Refused), "app.conf line 5: proxy_pass") {
		t.Fatalf("app = %+v", app)
	}
}

func TestBlocksThatDifferRefuseTheSite(t *testing.T) {
	files, err := ParseNginxDump([]byte("# configuration file /etc/nginx/conf.d/x.conf:\n" +
		"server { listen 80; server_name shop.example.com; root /var/www/shop; }\n" +
		"server { listen 443 ssl; server_name shop.example.com; root /var/www/other; }\n"))
	if err != nil {
		t.Fatal(err)
	}
	sites := ServerSites(files, nil, nil)
	if len(sites) != 1 || sites[0].Movable() || !strings.Contains(items(sites[0].Refused), "x.conf line 2: Another block for shop.example.com") {
		t.Fatalf("sites = %+v", sites)
	}
}

func TestBothWebServersNamingADomainIsRefused(t *testing.T) {
	files, err := ParseNginxDump([]byte("# configuration file /etc/nginx/conf.d/x.conf:\nserver { server_name shop.example.com; root /var/www/shop; }\n"))
	if err != nil {
		t.Fatal(err)
	}
	apache, err := ParseApache("/etc/httpd/conf.d/shop.conf", []byte("<VirtualHost *:8080>\nServerName shop.example.com\nDocumentRoot /var/www/shop\n</VirtualHost>\n"))
	if err != nil {
		t.Fatal(err)
	}
	sites := ServerSites(files, apache, nil)
	if len(sites) != 1 || sites[0].Movable() || !strings.Contains(items(sites[0].Refused), "Both nginx (/etc/nginx/conf.d/x.conf line 1) and Apache (/etc/httpd/conf.d/shop.conf line 1) name shop.example.com") {
		t.Fatalf("sites = %+v", sites)
	}
}

func TestADocumentRootOutsideTheWebFoldersIsRefused(t *testing.T) {
	for _, root := range []string{"/", "/etc", "/root/site", "/var/lib/mysql", "/var/www", "/home", "/var/www/a b", "/var/www/../etc", "/var/www/$x"} {
		if ValidDocRoot(root) {
			t.Errorf("%q is accepted", root)
		}
	}
	for _, root := range []string{"/var/www/html", "/home/shop/public_html", "/srv/www/site", "/usr/share/nginx/html", "/var/www/vhosts/example.com/httpdocs"} {
		if !ValidDocRoot(root) {
			t.Errorf("%q is refused", root)
		}
	}
	apache, err := ParseApache("/etc/httpd/conf.d/x.conf", []byte("<VirtualHost *:80>\nServerName x.example.com\nDocumentRoot /etc\n</VirtualHost>\n"))
	if err != nil {
		t.Fatal(err)
	}
	sites := ServerSites(nil, apache, nil)
	if len(sites) != 1 || sites[0].Movable() || !strings.Contains(items(sites[0].Refused), "is not below /var/www") {
		t.Fatalf("sites = %+v", sites)
	}
}

// httpdS is httpd -S on AlmaLinux 9 with two name-based sites.
const httpdS = `AH00558: httpd: Could not reliably determine the server's fully qualified domain name
VirtualHost configuration:
*:80                   is a NameVirtualHost
         default server wp.example.com (/etc/httpd/conf.d/wp.conf:1)
         port 80 namevhost wp.example.com (/etc/httpd/conf.d/wp.conf:1)
                 alias www.wp.example.com
         port 80 namevhost plain.example.com (/etc/httpd/conf.d/plain.conf:1)
*:443                  wp.example.com (/etc/httpd/conf.d/wp-ssl.conf:2)
ServerRoot: "/etc/httpd"
Main DocumentRoot: "/var/www/html"
Main ErrorLog: "/etc/httpd/logs/error_log"
`

func TestApacheVhostFilesAreListedOnce(t *testing.T) {
	files, err := ApacheFiles([]byte(httpdS))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(files, []string{"/etc/httpd/conf.d/wp.conf", "/etc/httpd/conf.d/plain.conf", "/etc/httpd/conf.d/wp-ssl.conf"}) {
		t.Fatalf("files = %v", files)
	}
	for _, f := range files {
		if _, err := ConfigFileCommand(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	for _, bad := range []string{"/etc/shadow", "/home/user/conf/web/x.conf", "/etc/httpd/../shadow", "/etc/httpd/conf.d/a b.conf", "/etc/httpd/conf.d/$(id).conf"} {
		if _, err := ConfigFileCommand(bad); err == nil {
			t.Errorf("%q is read", bad)
		}
	}
}

func TestApacheSitesMergeTheirTLSBlock(t *testing.T) {
	plain, err := ParseApache("/etc/httpd/conf.d/wp.conf", []byte("<VirtualHost *:80>\nServerName wp.example.com\nServerAlias www.wp.example.com\nDocumentRoot \"/var/www/wp/\"\n<Directory /var/www/wp>\nAllowOverride All\nRequire all granted\n</Directory>\n</VirtualHost>\n"))
	if err != nil {
		t.Fatal(err)
	}
	tls, err := ParseApache("/etc/httpd/conf.d/wp-ssl.conf", []byte("\n<VirtualHost *:443>\nServerName wp.example.com\nDocumentRoot /var/www/wp\nSSLEngine on\nSSLCertificateFile /etc/pki/tls/certs/wp.crt\nSSLCertificateKeyFile /etc/pki/tls/private/wp.key\n</VirtualHost>\n"))
	if err != nil {
		t.Fatal(err)
	}
	sites := ServerSites(nil, append(plain, tls...), nil)
	if len(sites) != 1 {
		t.Fatalf("sites = %+v", sites)
	}
	s := sites[0]
	if !s.Movable() || !s.WWW || s.DocRoot != "/var/www/wp" || s.TLS == nil || s.TLS.Certificate != "/etc/pki/tls/certs/wp.crt" || s.Server != "apache" {
		t.Fatalf("site = %+v", s)
	}
}

func TestPHPComesFromThePoolOrTheOnlyVersion(t *testing.T) {
	pools := ParseFPMPools([]byte("== /etc/php-fpm.d/www.conf\nlisten = /run/php-fpm/www.sock\n== /etc/php/8.2/fpm/pool.d/shop.conf\nlisten = \"/run/php/shop.sock\"\n== /etc/opt/remi/php74/php-fpm.d/old.conf\n  listen = 127.0.0.1:9074\n"))
	if len(pools) != 3 || pools[1].Version != "8.2" || pools[1].Listen[0] != "/run/php/shop.sock" || pools[2].Version != "7.4" || pools[0].Version != "" {
		t.Fatalf("pools = %+v", pools)
	}
	versions := ParseFPMVersions([]byte("== /usr/sbin/php-fpm PHP 8.0.30 (fpm-fcgi) (built: Aug  3 2023 17:13:08)\n== /opt/remi/php74/root/usr/sbin/php-fpm \n"))
	if versions["/usr/sbin/php-fpm"] != "8.0" || versions["/opt/remi/php74/root/usr/sbin/php-fpm"] != "7.4" {
		t.Fatalf("versions = %v", versions)
	}
	for pass, want := range map[string]string{
		"unix:/run/php-fpm/www.sock":                       "php8.0-fpm",
		`"proxy:unix:/run/php/shop.sock|fcgi://localhost"`: "php8.2-fpm",
		"proxy:fcgi://127.0.0.1:9074":                      "php7.4-fpm",
		"127.0.0.1:9074":                                   "php7.4-fpm",
		"unix:/run/other.sock":                             "",
	} {
		s := ServerSite{PHPPass: pass}
		s.ResolvePHP(pools, versions)
		if s.PHPSource != want {
			t.Errorf("%s: %q, want %q", pass, s.PHPSource, want)
		}
	}
	only := ServerSite{Server: "apache"}
	only.ResolvePHP(nil, map[string]string{"/usr/sbin/php-fpm": "8.3"})
	if only.PHPSource != "php8.3-fpm" || !strings.Contains(items(only.Notes), "runs PHP 8.3 only") || only.Notes[0].Part != "info" {
		t.Fatalf("only = %+v", only)
	}
	// An nginx block without fastcgi_pass runs no PHP.
	static := ServerSite{Server: "nginx"}
	static.ResolvePHP(nil, map[string]string{"/usr/sbin/php-fpm": "8.3"})
	if static.PHPSource != "" || len(static.Notes) != 0 {
		t.Fatalf("static = %+v", static)
	}
	for source, want := range map[string]string{"php8.2-fpm": "8.2 true", "php8.0-fpm": "8.0 true", "php7.4-fpm": "7.4 true", "php7.3-fpm": "7.4 false", "php5.6-fpm": "7.4 false", "php8.5-fpm": "8.4 false", "php9.0-fpm": "8.4 false", "": "8.3 false"} {
		v, exact := PHPVersion(source)
		if got := v + " " + map[bool]string{true: "true", false: "false"}[exact]; got != want {
			t.Errorf("%q: %s, want %s", source, got, want)
		}
	}
}

func TestStatNamesTheOwner(t *testing.T) {
	if c, _ := StatCommand("/var/www/wp"); c != "/usr/bin/stat -c '%n|%F|%U|%u|%a' -- /var /var/www /var/www/wp" {
		t.Fatalf("stat command = %q", c)
	}
	const parents = "/var|directory|root|0|755\n/var/www|directory|root|0|755\n"
	o, err := ParsePath([]byte(parents+"/var/www/wp|directory|www-data|33|2775\n"), "/var/www/wp")
	if err != nil || o.Name != "www-data" || o.UID != 33 {
		t.Fatalf("%+v %v", o, err)
	}
	// A home folder the site's own user holds is on the way to its root.
	home := "/home|directory|root|0|755\n/home/alice|directory|alice|1001|711\n/home/alice/public_html|directory|alice|1001|750\n"
	if o, err := ParsePath([]byte(home), "/home/alice/public_html"); err != nil || o.Name != "alice" {
		t.Fatalf("a home folder: %+v %v", o, err)
	}
	// A link anywhere on the way is refused, not only at the end: stat
	// would follow /var/www/x to wherever it points.
	for _, link := range []string{
		parents + "/var/www/wp|symbolic link|root|0|777\n",
		"/var|directory|root|0|755\n/var/www|symbolic link|root|0|777\n/var/www/wp|directory|root|0|755\n",
	} {
		if _, err := ParsePath([]byte(link), "/var/www/wp"); !errors.Is(err, ErrNotFolder) {
			t.Errorf("a link on the way: %v", err)
		}
	}
	// A folder on the way that another user could swap for a link: root's
	// with group or other write, another user's, or the user's own on the
	// way to a root-owned root (the user could lead root anywhere).
	for _, c := range []struct{ out, root, folder string }{
		{"/var|directory|root|0|755\n/var/www|directory|root|0|777\n/var/www/wp|directory|apache|48|755\n", "/var/www/wp", "/var/www"},
		{"/var|directory|root|0|755\n/var/www|directory|root|0|775\n/var/www/wp|directory|apache|48|755\n", "/var/www/wp", "/var/www"},
		{"/var|directory|root|0|755\n/var/www|directory|bob|1002|755\n/var/www/wp|directory|apache|48|755\n", "/var/www/wp", "/var/www"},
		{"/home|directory|root|0|755\n/home/alice|directory|alice|1001|711\n/home/alice/etc|directory|root|0|755\n", "/home/alice/etc", "/home/alice"},
	} {
		var changeable *PathError
		if _, err := ParsePath([]byte(c.out), c.root); !errors.As(err, &changeable) || changeable.Folder != c.folder {
			t.Errorf("%q: %v", c.out, err)
		}
	}
	for _, bad := range []string{
		parents + "/var/www/wp|directory|UNKNOWN user|1001|755\n",
		parents + "/var/www/wp|directory|root|5|755\n",
		parents + "/var/www/wp|directory|alice|-1|755\n",
		parents + "/var/www/wp|directory|alice|1001|755",
		parents + "/var/www/wp|directory|alice|1001\n",
		parents + "/var/www/wp|directory|alice|1001|9z\n",
		parents + "/var/www/other|directory|alice|1001|755\n",
		"/var/www/wp|directory|alice|1001|755\n",
	} {
		if _, err := ParsePath([]byte(bad), "/var/www/wp"); err == nil {
			t.Errorf("%q is read", bad)
		}
	}
	if c, _ := RootTreeCommand("/var/www/wp"); c != `/usr/bin/find -P /var/www/wp -xdev \( ! -uid 0 -o -type d \( -perm -0002 -o -perm -0020 \) \) -print -quit` {
		t.Fatalf("root tree command = %q", c)
	}
	if _, err := RootTreeCommand("/etc"); err == nil {
		t.Fatal("a folder outside the web roots is walked")
	}
	if c, _ := WPConfigCommand("/var/www/wp", Owner{Name: "apache", UID: 48}); c != "/usr/sbin/runuser -u apache -- /usr/bin/head -c 262145 -- /var/www/wp/wp-config.php" {
		t.Fatalf("wp-config command = %q", c)
	}
	if c, _ := WPConfigCommand("/var/www/wp", Owner{Name: "root", UID: 0}); c != "/usr/bin/head -c 262145 -- /var/www/wp/wp-config.php" {
		t.Fatalf("root's wp-config command = %q", c)
	}
	if _, err := CrontabCommand(Owner{Name: "root", UID: 0}); err == nil {
		t.Fatal("root's crontab is read for a site")
	}
	if n, err := ParseDiskMiB([]byte("42\t/var/www/wp\n")); err != nil || n != 42 {
		t.Fatalf("du = %d %v", n, err)
	}
}

func TestNamesHere(t *testing.T) {
	cases := []struct {
		owner  Owner
		domain string
		want   string
	}{
		{Owner{"alice", 1001}, "blog.example.com", "alice"},
		{Owner{"apache", 48}, "wp.example.com", "wpsite"},
		{Owner{"www-data", 33}, "www.my-shop.example.com", "myshop"},
		{Owner{"root", 0}, "1.example.com", "site1"},
		{Owner{"Alice", 1001}, "averyveryverylongname.example.com", "averyveryverylon"},
	}
	for _, c := range cases {
		if got := AccountName(c.owner, c.domain); got != c.want {
			t.Errorf("%+v %s: %q, want %q", c.owner, c.domain, got, c.want)
		}
	}
	for _, c := range []struct{ name, want string }{{"wordpress", "wp_wordpress"}, {"wp_site", "wp_site"}, {"my-db", "wp_my_db"}} {
		if got, ok := HereName("wp", c.name, 64); !ok || got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
	if _, ok := HereName("wp", strings.Repeat("u", 46), 47); ok {
		t.Error("a name past the limit is accepted")
	}
}

func TestWPConfigIsPointedAtTheDatabaseHere(t *testing.T) {
	in := "<?php\n// define('DB_NAME', 'commented');\ndefine( 'DB_NAME', 'wordpress' );\ndefine('DB_USER', \"wpuser\");\ndefine('DB_PASSWORD', 'p@ss\\'word');\n/* define('DB_HOST', 'x'); */\ndefine('DB_HOST', '127.0.0.1:3306');\ndefine('DB_NAME', 'second');\n$table_prefix = 'wp_';\n"
	out, err := RewriteWPConfig([]byte(in), "wp_wordpress", "wp_wpuser")
	if err != nil {
		t.Fatal(err)
	}
	want := "<?php\n// define('DB_NAME', 'commented');\ndefine( 'DB_NAME', 'wp_wordpress' );\ndefine('DB_USER', 'wp_wpuser');\ndefine('DB_PASSWORD', 'p@ss\\'word');\n/* define('DB_HOST', 'x'); */\ndefine('DB_HOST', 'localhost');\ndefine('DB_NAME', 'second');\n$table_prefix = 'wp_';\n"
	if string(out) != want {
		t.Fatalf("got:\n%s", out)
	}
	c, err := ParseWPConfig(out)
	if err != nil || c.Name != "wp_wordpress" || c.User != "wp_wpuser" || c.Password != "p@ss'word" || !c.LocalDatabase() {
		t.Fatalf("read back: %+v %v", c, err)
	}
	if _, err := RewriteWPConfig([]byte(in), "bad name", "u"); err == nil {
		t.Fatal("a name with a space is written")
	}
	if _, err := RewriteWPConfig([]byte("<?php define('DB_NAME', getenv('X'));"), "a", "b"); !errors.Is(err, ErrWPConfig) {
		t.Fatalf("an expression: %v", err)
	}
}

// The .htaccess files an nginx site's rules become are ones the copy's own
// scan converts: OpenLiteSpeed acts on all of them, the closed folder
// becomes a protected folder, and the redirect moves into the vhost.
func TestNginxRulesConvertAsTheCopyConvertsThem(t *testing.T) {
	blog := dumpSites(t)[1]
	dir := t.TempDir()
	for folder, text := range blog.Htaccess {
		at := filepath.Join(dir, folder)
		if err := os.MkdirAll(at, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(at, ".htaccess"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	report, err := htaccess.Scan(dir, htaccess.LayoutSingle, htaccess.DefaultLimits())
	if err != nil || len(report.Sites) != 1 {
		t.Fatalf("scan: %v %+v", err, report)
	}
	conv := htaccess.ConvertSite(report.Sites[0])
	if !conv.Native || len(conv.Refused) != 0 {
		t.Fatalf("not native: %+v", conv)
	}
	if len(conv.Rules) != 1 || conv.Rules[0].Path != "/private/" || len(conv.Redirects) != 1 || conv.Redirects[0].Pattern != "^/old-page$" || conv.Redirects[0].Status != 301 {
		t.Fatalf("conversion = %+v", conv)
	}
}

func TestBlocksWithOtherPHPValuesRefuseTheSite(t *testing.T) {
	files, err := ParseNginxDump([]byte("# configuration file /etc/nginx/conf.d/x.conf:\n" +
		"server { listen 80; server_name shop.example.com; root /var/www/shop; location ~ \\.php$ { fastcgi_pass unix:/run/php/php8.2-fpm.sock; fastcgi_param PHP_VALUE \"memory_limit=256M\"; } }\n" +
		"server { listen 443 ssl; server_name shop.example.com; root /var/www/shop; location ~ \\.php$ { fastcgi_pass unix:/run/php/php8.2-fpm.sock; fastcgi_param PHP_VALUE \"memory_limit=512M\"; } }\n" +
		"server { listen 80; server_name blog.example.com; root /var/www/blog; location ~ \\.php$ { fastcgi_pass unix:/run/php/php8.2-fpm.sock; fastcgi_param PHP_VALUE \"memory_limit=256M\"; } }\n" +
		"server { listen 443 ssl; server_name blog.example.com; root /var/www/blog; location ~ \\.php$ { fastcgi_pass unix:/run/php/php8.2-fpm.sock; fastcgi_param PHP_VALUE \"memory_limit=256M\"; } }\n"))
	if err != nil {
		t.Fatal(err)
	}
	sites := ServerSites(files, nil, nil)
	if len(sites) != 2 || sites[0].Domain != "blog.example.com" || !sites[0].Movable() || len(sites[0].PHPValue.Settings) != 1 {
		t.Fatalf("sites = %+v", sites)
	}
	if sites[1].Movable() || !strings.Contains(items(sites[1].Refused), "x.conf line 2: Another block for shop.example.com") {
		t.Fatalf("shop = %+v", sites[1])
	}
}

// fpmPools is FPMPoolsCommand's answer from a server with RHEL's www pool
// and a Debian file holding two pools of its own, after PHP-FPM's
// [global] section, which is no pool.
const fpmPools = "== /etc/php-fpm.d/www.conf\n" +
	"4:[www]\n" +
	"38:listen = /run/php-fpm/www.sock\n" +
	"415:php_admin_value[error_log] = /var/log/php-fpm/www-error.log\n" +
	"416:php_admin_flag[log_errors] = on\n" +
	"== /etc/php/8.2/fpm/pool.d/sites.conf\n" +
	"1:[global]\n" +
	"2:php_value[memory_limit] = 1G\n" +
	"3:[shop]\n" +
	"4:listen = /run/php/shop.sock\n" +
	"5:php_admin_value[memory_limit] = 512M\n" +
	"6:php_value [upload_max_filesize] = 64M\n" +
	"7:php_value[ max_input_vars] = 5000\n" +
	"8:php_value[memory_limit] = 128M\n" +
	"9:  [blog]\n" +
	"10:listen = /run/php/blog.sock\n" +
	"11:php_flag[display_errors] = on\n"

func TestParseFPMPoolsReadsEachPoolsPHPLines(t *testing.T) {
	pools := ParseFPMPools([]byte(fpmPools))
	if len(pools) != 3 {
		t.Fatalf("pools = %+v", pools)
	}
	www, shop, blog := pools[0], pools[1], pools[2]
	if www.File != "/etc/php-fpm.d/www.conf" || www.Name != "www" || www.Version != "" || !slices.Equal(www.Listen, []string{"/run/php-fpm/www.sock"}) || len(www.PHP) != 2 {
		t.Fatalf("www = %+v", www)
	}
	wantShop := []htaccess.PoolLine{
		{Line: 5, Directive: "php_admin_value", Name: "memory_limit", Value: " 512M"},
		{Line: 6, Directive: "php_value", Name: "upload_max_filesize", Value: " 64M"},
		{Line: 7, Directive: "php_value", Name: " max_input_vars", Value: " 5000"},
		{Line: 8, Directive: "php_value", Name: "memory_limit", Value: " 128M"},
	}
	if shop.File != "/etc/php/8.2/fpm/pool.d/sites.conf" || shop.Name != "shop" || shop.Version != "8.2" || !slices.Equal(shop.PHP, wantShop) {
		t.Fatalf("shop = %+v", shop)
	}
	if blog.Name != "blog" || blog.Version != "8.2" || !slices.Equal(blog.Listen, []string{"/run/php/blog.sock"}) || len(blog.PHP) != 1 || blog.PHP[0].Line != 11 {
		t.Fatalf("blog = %+v", blog)
	}
}

func TestParseFPMPoolsIsBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("== /etc/php-fpm.d/www.conf\n1:[www]\n2:listen = /run/www.sock\n")
	for i := range MaxPoolPHPLines + 1 {
		fmt.Fprintf(&b, "%d:php_value[memory_limit] = %dM\n", i+3, i+1)
	}
	for i := range MaxFPMPools + 5 {
		fmt.Fprintf(&b, "== /etc/php-fpm.d/p%d.conf\n1:[p%d]\n", i, i)
	}
	pools := ParseFPMPools([]byte(b.String()))
	if len(pools) != MaxFPMPools || len(pools[0].PHP) != MaxPoolPHPLines || !pools[0].Clipped {
		t.Fatalf("%d pools, %d lines, clipped %v", len(pools), len(pools[0].PHP), pools[0].Clipped)
	}
	s := ServerSite{Server: "nginx", PHPPass: "unix:/run/www.sock"}
	s.ResolvePHP(pools[:1], nil)
	if len(s.PoolPHP.Settings) != 0 || !strings.Contains(items(s.Notes), "more PHP settings than Sifruno reads (128)") {
		t.Fatalf("clipped pool: %+v", s)
	}
	// DirectAdmin's files, whose pools start at their section, keep the
	// same bound.
	b.Reset()
	for i := range MaxFPMPools + 5 {
		fmt.Fprintf(&b, "== /usr/local/directadmin/data/users/u%d/php/php-fpm83.conf\n1:[u%d]\n2:listen = /usr/local/php83/sockets/$pool.sock\n", i, i)
	}
	if pools := ParseFPMPools([]byte(b.String())); len(pools) != MaxFPMPools || pools[MaxFPMPools-1].Listen[0] != fmt.Sprintf("/usr/local/php83/sockets/u%d.sock", MaxFPMPools-1) {
		t.Fatalf("%d DirectAdmin pools", len(pools))
	}
}

func TestResolvePHPTakesThePoolsSettings(t *testing.T) {
	pools := ParseFPMPools([]byte(fpmPools))
	versions := map[string]string{"/usr/sbin/php-fpm": "8.0"}

	// nginx's fastcgi_pass names the shop pool: a php_admin line wins
	// over a php_value one, and the name with a space set nothing.
	shop := ServerSite{Server: "nginx", PHPPass: "unix:/run/php/shop.sock", Where: "/etc/nginx/conf.d/shop.conf line 1"}
	shop.ResolvePHP(pools, versions)
	f := "/etc/php/8.2/fpm/pool.d/sites.conf"
	want := []htaccess.PHPSetting{
		{File: f, Line: 5, Name: "memory_limit", Value: "512M", Admin: true},
		{File: f, Line: 6, Name: "upload_max_filesize", Value: "64M"},
	}
	if shop.PHPSource != "php8.2-fpm" || shop.Pool != f+" [shop]" || !slices.Equal(shop.PoolPHP.Settings, want) || !slices.Equal(shop.PoolPHP.Locked, []string{"memory_limit"}) {
		t.Fatalf("shop = %+v", shop)
	}
	if len(shop.Notes) != 1 || shop.Notes[0].Part != "php" || shop.Notes[0].Where != f+" line 7" || !strings.Contains(shop.Notes[0].Text, "The PHP setting max_input_vars in the website's PHP-FPM pool is not carried: PHP-FPM takes the name between the brackets as written") {
		t.Fatalf("shop notes = %+v", shop.Notes)
	}

	// A version the socket already named keeps it, and the pool still
	// gives its settings.
	blog := ServerSite{Server: "nginx", PHPPass: "unix:/run/php/blog.sock", PHPSource: "php8.1-fpm"}
	blog.ResolvePHP(pools, versions)
	if blog.PHPSource != "php8.1-fpm" || len(blog.PoolPHP.Settings) != 1 || blog.PoolPHP.Settings[0].Name != "display_errors" {
		t.Fatalf("blog = %+v", blog)
	}

	// An Apache virtual host without a handler takes the server's only
	// pool; where PHP kept its log is the old server's own.
	rhel := ServerSite{Server: "apache"}
	rhel.ResolvePHP(pools[:1], versions)
	if rhel.Pool != "/etc/php-fpm.d/www.conf [www]" || len(rhel.PoolPHP.Settings) != 1 || rhel.PHPSource != "php8.0-fpm" || !strings.Contains(items(rhel.Notes), "told PHP where the old server keeps its error log, sessions, caches or temporary files (error_log)") {
		t.Fatalf("rhel = %+v", rhel)
	}

	// With several pools and none named, no pool's settings carry.
	several := ServerSite{Server: "apache"}
	several.ResolvePHP(pools, versions)
	if several.Pool != "" || len(several.PoolPHP.Settings) != 0 || !strings.Contains(items(several.Notes), "several PHP-FPM pools and the website's virtual host names none of them") {
		t.Fatalf("several = %+v", several)
	}

	// A handler no pool file listens at: its settings are not known.
	other := ServerSite{Server: "nginx", PHPPass: "unix:/opt/plesk/php/8.2/run/shop.sock"}
	other.ResolvePHP(pools, versions)
	if other.Pool != "" || !strings.Contains(items(other.Notes), "is in none of the pool files Sifruno reads") {
		t.Fatalf("other = %+v", other)
	}
}

// Pool files shaped as the hosting panels write them, as FPMPoolsCommand
// prints them. Plesk's own PHP builds keep one pool per domain whose
// socket is named relative to the pool's prefix (the file quoted in
// talk.plesk.com/threads/access-system-environment-variables-with-php-fpm.360423;
// the section stands on line 11, support.plesk.com/hc/en-us/articles/13499258674327).
const pleskPoolAnswer = "== /opt/plesk/php/8.2/etc/php-fpm.d/example.com.conf\n" +
	"11:[example.com]\n" +
	"13:prefix = /var/www/vhosts/system/$pool\n" +
	"17:listen = php-fpm.sock\n" +
	"30:php_value[memory_limit] = 512M\n" +
	"31:php_value[open_basedir] = \"/var/www/vhosts/example.com/:/tmp/\"\n"

// DirectAdmin keeps one pool per user, named for the user, whose socket
// names the pool (its php-fpm.conf template, quoted in
// forum.directadmin.com/threads/php-setting-override-working-or-not.66772).
const daPoolAnswer = "== /usr/local/directadmin/data/users/alice/php/php-fpm74.conf\n" +
	"5:[alice]\n" +
	"9:listen = /usr/local/php74/sockets/$pool.sock\n" +
	"20:php_admin_value[sendmail_path] = /usr/sbin/sendmail -t -i -f alice@example.com\n"

// poolSummary puts what a test checks of a pool on one line.
func poolSummary(p FPMPool) string {
	return fmt.Sprintf("%s [%s] %v prefix=%q version=%s php=%d", p.File, p.Name, p.Listen, p.Prefix, p.Version, len(p.PHP))
}

func TestParseFPMPoolsReadsThePanelsPools(t *testing.T) {
	long := strings.Repeat("n", 64)
	for _, c := range []struct {
		name, answer string
		want         []string
	}{
		{"Plesk: a socket below the pool's prefix, the version from the folder", pleskPoolAnswer, []string{
			`/opt/plesk/php/8.2/etc/php-fpm.d/example.com.conf [example.com] [/var/www/vhosts/system/example.com/php-fpm.sock] prefix="/var/www/vhosts/system/example.com" version=8.2 php=2`,
		}},
		{"DirectAdmin: the user's pool, $pool in its socket, the version from the name", daPoolAnswer, []string{
			`/usr/local/directadmin/data/users/alice/php/php-fpm74.conf [alice] [/usr/local/php74/sockets/alice.sock] prefix="" version=7.4 php=1`,
		}},
		{"DirectAdmin: a user's file speaks for no other pool", "== /usr/local/directadmin/data/users/alice/php/php-fpm81.conf\n" +
			"1:listen = /usr/local/php81/sockets/bob.sock\n2:php_admin_value[disable_functions] = \"\"\n" +
			"3:[bob]\n4:listen = /usr/local/php81/sockets/bob.sock\n5:php_admin_value[open_basedir] = none\n" +
			"6:[alice]\n7:listen = /usr/local/php81/sockets/$pool.sock\n" +
			"8:[global]\n9:listen = /usr/local/php81/sockets/x.sock\n", []string{
			`/usr/local/directadmin/data/users/alice/php/php-fpm81.conf [alice] [/usr/local/php81/sockets/alice.sock] prefix="" version=8.1 php=0`,
		}},
		{"HestiaCP: Debian's folder (install/deb/php-fpm/multiphp.tpl, github.com/hestiacp/hestiacp)", "== /etc/php/8.3/fpm/pool.d/blog.example.com.conf\n" +
			"8:[blog.example.com]\n9:listen = /run/php/php8.3-fpm-blog.example.com.sock\n22:php_admin_value[upload_tmp_dir] = /home/blog/tmp\n", []string{
			`/etc/php/8.3/fpm/pool.d/blog.example.com.conf [blog.example.com] [/run/php/php8.3-fpm-blog.example.com.sock] prefix="" version=8.3 php=1`,
		}},
		{"a relative socket without a prefix stays as written", "== /etc/php-fpm.d/www.conf\n1:[www]\n2:listen = www.sock\n", []string{
			`/etc/php-fpm.d/www.conf [www] [www.sock] prefix="" version= php=0`,
		}},
		{"a prefix relative to PHP-FPM's own leaves the socket as written", "== /etc/php-fpm.d/www.conf\n1:[www]\n2:prefix = pools/$pool\n3:listen = php-fpm.sock\n", []string{
			`/etc/php-fpm.d/www.conf [www] [php-fpm.sock] prefix="pools/www" version= php=0`,
		}},
		{"addresses and ports are no sockets", "== /etc/php-fpm.d/www.conf\n1:[www]\n2:prefix = /srv/fpm/$pool\n3:listen = 127.0.0.1:9000\n4:listen = 9001\n5:listen = [::1]:9002\n6:listen = '/run/$pool.sock'\n", []string{
			`/etc/php-fpm.d/www.conf [www] [127.0.0.1:9000 9001 [::1]:9002 /run/www.sock] prefix="/srv/fpm/www" version= php=0`,
		}},
		{"the last prefix counts, and a trailing slash or a dot names the same socket", "== /etc/php-fpm.d/www.conf\n1:[shop]\n2:prefix = /old\n3:prefix = \"/var/www/vhosts/system/$pool/\"\n4:listen = ./php-fpm.sock\n", []string{
			`/etc/php-fpm.d/www.conf [shop] [/var/www/vhosts/system/shop/php-fpm.sock] prefix="/var/www/vhosts/system/shop/" version= php=0`,
		}},
		{"$pool before any section names no pool", "== /etc/php-fpm.d/a.conf\n1:listen = /run/$pool.sock\n", []string{
			`/etc/php-fpm.d/a.conf [] [/run/$pool.sock] prefix="" version= php=0`,
		}},
		{"a name that would grow the prefix past the bound leaves it as written", "== /etc/php-fpm.d/a.conf\n1:[" + long + "]\n2:prefix = /" + strings.Repeat("$pool/", 100) + "\n3:listen = php-fpm.sock\n", []string{
			"/etc/php-fpm.d/a.conf [" + long + "] [php-fpm.sock] prefix=\"/" + strings.Repeat("$pool/", 100) + "\" version= php=0",
		}},
	} {
		var got []string
		for _, p := range ParseFPMPools([]byte(c.answer)) {
			got = append(got, poolSummary(p))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestParseFPMVersionsReadsThePanelsPrograms(t *testing.T) {
	versions := ParseFPMVersions([]byte("== /opt/plesk/php/8.2/sbin/php-fpm PHP 8.2.30 (fpm-fcgi) (built: Nov 20 2025 10:00:00)\n" +
		"== /opt/plesk/php/8.3/sbin/php-fpm \n" +
		"== /usr/local/php74/sbin/php-fpm74 PHP 7.4.33 (fpm-fcgi) (built: Nov  3 2022 13:00:00)\n" +
		"== /usr/local/php81/sbin/php-fpm81 \n" +
		"== /usr/local/php81/sbin/php-fpm \n" +
		"== /opt/plesk/php/8.4/bin/php \n"))
	want := map[string]string{
		"/opt/plesk/php/8.2/sbin/php-fpm": "8.2",
		"/opt/plesk/php/8.3/sbin/php-fpm": "8.3",
		"/usr/local/php74/sbin/php-fpm74": "7.4",
		"/usr/local/php81/sbin/php-fpm81": "8.1",
	}
	if !maps.Equal(versions, want) {
		t.Fatalf("versions = %v", versions)
	}
}

// A Plesk site's Apache handler (a generated configuration's
// "SetHandler proxy:unix:/var/www/vhosts/system/DOMAIN/php-fpm.sock|fcgi://127.0.0.1:9000")
// finds its pool through the prefix, and a DirectAdmin user's site finds
// the pool its socket names; the pool a user's file declares for another
// user is not there to be found.
func TestResolvePHPFindsThePanelsPools(t *testing.T) {
	pools := ParseFPMPools([]byte(pleskPoolAnswer + daPoolAnswer +
		"== /usr/local/directadmin/data/users/mallory/php/php-fpm74.conf\n1:[bob]\n2:listen = /usr/local/php74/sockets/bob.sock\n3:php_admin_value[disable_functions] = \"\"\n"))
	versions := map[string]string{"/opt/plesk/php/8.2/sbin/php-fpm": "8.2", "/usr/local/php74/sbin/php-fpm74": "7.4", "/usr/sbin/php-fpm": "8.0"}
	for _, c := range []struct {
		site              ServerSite
		pool, source, php string
	}{
		{ServerSite{Server: "apache", PHPPass: "proxy:unix:/var/www/vhosts/system/example.com/php-fpm.sock|fcgi://127.0.0.1:9000"},
			"/opt/plesk/php/8.2/etc/php-fpm.d/example.com.conf [example.com]", "php8.2-fpm", "memory_limit"},
		{ServerSite{Server: "nginx", PHPPass: "unix:/usr/local/php74/sockets/alice.sock"},
			"/usr/local/directadmin/data/users/alice/php/php-fpm74.conf [alice]", "php7.4-fpm", ""},
		{ServerSite{Server: "apache", PHPPass: "proxy:unix:/usr/local/php74/sockets/bob.sock|fcgi://localhost"},
			"", "", ""},
	} {
		s := c.site
		s.ResolvePHP(pools, versions)
		var names []string
		for _, p := range s.PoolPHP.Settings {
			names = append(names, p.Name)
		}
		if s.Pool != c.pool || s.PHPSource != c.source || strings.Join(names, ",") != c.php {
			t.Errorf("%s: pool %q, source %q, settings %v", c.site.PHPPass, s.Pool, s.PHPSource, names)
		}
	}
}

// httpdSPlesk is httpd -S on a Plesk server: Apache behind nginx on 7080
// and 7081, each domain's virtual host in the link Plesk keeps in
// plesk.conf.d (talk.plesk.com/threads/lets-encrypt-extension.336954/page-8,
// talk.plesk.com/threads/v-11-5-30-webmail-alias-horde-webmail-instead-of-webmail.296578).
const httpdSPlesk = `VirtualHost configuration:
*:7080                 is a NameVirtualHost
         default server default (/etc/httpd/conf/plesk.conf.d/server.conf:75)
         port 7080 namevhost default (/etc/httpd/conf/plesk.conf.d/server.conf:75)
         port 7080 namevhost example.com (/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf:124)
                 alias www.example.com
                 alias ipv4.example.com
*:7081                 is a NameVirtualHost
         port 7081 namevhost example.com (/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf:10)
                 alias www.example.com
Syntax OK
`

func TestPleskVirtualHostsAreReadWhereHttpdSNamesThem(t *testing.T) {
	files, err := ApacheFiles([]byte(httpdSPlesk))
	if err != nil || !slices.Equal(files, []string{"/etc/httpd/conf/plesk.conf.d/server.conf", "/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf"}) {
		t.Fatalf("files = %v %v", files, err)
	}
	for _, c := range []struct {
		file string
		read bool
	}{
		{"/etc/httpd/conf/plesk.conf.d/server.conf", true},
		{"/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf", true},
		{"/etc/apache2/plesk.conf.d/vhosts/example.com.conf", true},
		{"/usr/local/directadmin/data/users/alice/httpd.conf", true},
		// The files the links lead to are not named by httpd -S, and
		// /var/www holds the websites' own files.
		{"/var/www/vhosts/system/example.com/conf/last_httpd.conf", false},
		{"/var/www/vhosts/system/example.com/conf/httpd.conf", false},
		{"/var/www/vhosts/example.com/httpdocs/httpd.conf", false},
		{"/etc/httpdx/conf/plesk.conf.d/server.conf", false},
		{"/etc/httpd/conf/plesk.conf.d/vhosts/../../../../shadow", false},
		{"/opt/plesk/php/8.2/etc/php-fpm.d/example.com.conf", false},
	} {
		command, err := ConfigFileCommand(c.file)
		if (err == nil) != c.read {
			t.Errorf("%s: read %v, want %v", c.file, err == nil, c.read)
		}
		if c.read && command != "/usr/bin/head -c 1048577 -- "+c.file {
			t.Errorf("%s: command %q", c.file, command)
		}
	}
}

// below runs a command's for list below root instead of /: the same loop,
// tests and grep, on files a test lays out.
func below(t *testing.T, command, root string) string {
	t.Helper()
	head, rest, ok := strings.Cut(command, " in ")
	list, body, ok2 := strings.Cut(rest, "; do ")
	if !ok || !ok2 {
		t.Fatalf("not a for loop: %s", command)
	}
	words := strings.Fields(list)
	for i, w := range words {
		words[i] = root + w
	}
	body = strings.ReplaceAll(body, "in /usr/local/directadmin/", "in "+root+"/usr/local/directadmin/")
	return head + " in " + strings.Join(words, " ") + "; do " + body
}

// fpmPoolsBelow is FPMPoolsCommand with the old server's root R set to
// root: the same command, run on files a test lays out.
func fpmPoolsBelow(t *testing.T, root string) string {
	t.Helper()
	command, ok := strings.CutPrefix(FPMPoolsCommand, "R=; ")
	if !ok || strings.Count(FPMPoolsCommand, "R=") != 1 {
		t.Fatalf("FPMPoolsCommand does not set R first: %s", FPMPoolsCommand)
	}
	return "R=" + root + "; " + command
}

// The commands themselves, run by a POSIX shell on the panels' folders laid
// out below a temporary root: the globs find the panels' files, a link in a
// DirectAdmin user's folder is not followed, and grep prints the prefix.
// With no main configuration there, each pool file is read on its own.
func TestFPMCommandsFindThePanelsFiles(t *testing.T) {
	if _, err := os.Stat("/usr/bin/grep"); err != nil {
		t.Skip("no /usr/bin/grep")
	}
	root := t.TempDir()
	write := func(name, text string, mode os.FileMode) {
		t.Helper()
		at := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("/opt/plesk/php/8.2/etc/php-fpm.d/example.com.conf", "; ATTENTION!\n[example.com]\n; Don't override following options\nprefix = /var/www/vhosts/system/$pool\nuser = example\ngroup = psacln\n\nlisten = php-fpm.sock\nlisten.owner = root\nlisten.group = psaserv\nlisten.mode = 0660\nphp_value[memory_limit] = 512M\n", 0o644)
	write("/usr/local/directadmin/data/users/alice/php/php-fpm74.conf", "\n[alice]\nuser = $pool\ngroup = $pool\n\nlisten = /usr/local/php74/sockets/$pool.sock\nlisten.owner = $pool\nlisten.mode = 660\n", 0o644)
	write("/usr/local/directadmin/data/users/alice/php/php-fpm.conf.custom1", "[alice]\nlisten = /tmp/x.sock\n", 0o644)
	write("/root/secret.conf", "[mallory]\nlisten = /usr/local/php81/sockets/$pool.sock\n", 0o600)
	if err := os.MkdirAll(filepath.Join(root, "/usr/local/directadmin/data/users/mallory/php"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "/root/secret.conf"), filepath.Join(root, "/usr/local/directadmin/data/users/mallory/php/php-fpm81.conf")); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("/bin/sh", "-c", fpmPoolsBelow(t, root)).Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var got []string
	for _, p := range ParseFPMPools([]byte(strings.ReplaceAll(string(out), root, ""))) {
		got = append(got, poolSummary(p))
	}
	want := []string{
		`/opt/plesk/php/8.2/etc/php-fpm.d/example.com.conf [example.com] [/var/www/vhosts/system/example.com/php-fpm.sock] prefix="/var/www/vhosts/system/example.com" version=8.2 php=1`,
		`/usr/local/directadmin/data/users/alice/php/php-fpm74.conf [alice] [/usr/local/php74/sockets/alice.sock] prefix="" version=7.4 php=0`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pools:\n got %q\nwant %q\nanswer:\n%s", got, want, out)
	}

	program := "#!/bin/sh\necho 'PHP 8.2.30 (fpm-fcgi) (built: Nov 20 2025 10:00:00)'\n"
	write("/opt/plesk/php/8.2/sbin/php-fpm", program, 0o755)
	write("/usr/local/php74/sbin/php-fpm74", "#!/bin/sh\nexit 1\n", 0o755)
	write("/usr/local/php74/sbin/php-fpm", program, 0o644)
	out, err = exec.Command("/bin/sh", "-c", below(t, FPMVersionsCommand, root)).Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	versions := ParseFPMVersions([]byte(strings.ReplaceAll(string(out), root, "")))
	if !maps.Equal(versions, map[string]string{"/opt/plesk/php/8.2/sbin/php-fpm": "8.2", "/usr/local/php74/sbin/php-fpm74": "7.4"}) {
		t.Fatalf("versions = %v\nanswer:\n%s", versions, out)
	}
}

// TestResolvePHPWithTwoPoolsOnOneAddress: only one of them can listen
// there, so neither's settings carry and their versions must agree; a
// socket written unix:/// is the same path.
func TestResolvePHPWithTwoPoolsOnOneAddress(t *testing.T) {
	pools := ParseFPMPools([]byte("== /etc/php/8.2/fpm/pool.d/a.conf\n1:[a]\n2:listen = /run/php/shop.sock\n3:php_value[memory_limit] = 256M\n" +
		"== /etc/php/8.3/fpm/pool.d/b.conf\n1:[b]\n2:listen = /run/php/shop.sock\n3:php_value[memory_limit] = 512M\n" +
		"== /etc/php/8.3/fpm/pool.d/c.conf\n1:[c]\n2:listen = /run/php/blog.sock\n3:php_value[memory_limit] = 128M\n"))
	s := ServerSite{Server: "apache", Where: "shop.conf line 1", PHPPass: "proxy:unix:///run/php/shop.sock|fcgi://localhost"}
	s.ResolvePHP(pools, nil)
	if s.Pool != "" || len(s.PoolPHP.Settings) != 0 || s.PHPSource != "" ||
		!strings.Contains(items(s.Notes), "Two PHP-FPM pools (/etc/php/8.2/fpm/pool.d/a.conf [a] and /etc/php/8.3/fpm/pool.d/b.conf [b]) name the address the website's PHP is handed to (/run/php/shop.sock)") {
		t.Fatalf("pool %q, settings %+v, source %q, notes:\n%s", s.Pool, s.PoolPHP.Settings, s.PHPSource, items(s.Notes))
	}
	blog := ServerSite{Server: "nginx", PHPPass: "unix:///run/php//blog.sock"}
	blog.ResolvePHP(pools, nil)
	if blog.Pool != "/etc/php/8.3/fpm/pool.d/c.conf [c]" || blog.PHPSource != "php8.3-fpm" {
		t.Fatalf("pool %q, source %q", blog.Pool, blog.PHPSource)
	}
}

// execStart reads the program, php.ini and configuration of a php-fpm
// command only in the forms php_getopt reads them as written (php-src
// main/getopt.c, sapi/fpm/fpm/fpm_main.c), and none of a command systemd
// would split or expand.
func TestExecStartReadsPHPFPMsOptions(t *testing.T) {
	const fpm = "/opt/plesk/php/8.3/sbin/php-fpm"
	for _, c := range []struct {
		command, program, ini, config string
	}{
		{fpm + " -c /a/php.ini --fpm-config /a/php-fpm.conf --nodaemonize", fpm, "/a/php.ini", "/a/php-fpm.conf"},
		{fpm + "   --php-ini=/a/php.ini -y /a/c.conf -F -R -O -g /run/x.pid --pid=/run/y.pid -p /srv --prefix=/srv", fpm, "/a/php.ini", "/a/c.conf"},
		{fpm + " -c /a -c /b --fpm-config /x --fpm-config=/y", fpm, "/b", "/y"},
		{fpm + " -c /a/php.ini -n --fpm-config /a/c", fpm, "", "/a/c"},
		{fpm + " --no-php-ini -c /a/php.ini", fpm, "", ""},
		{fpm, fpm, "", ""},
		{"/usr/sbin/php-fpm8.3 --nodaemonize --fpm-config /etc/php/8.3/fpm/php-fpm.conf", "/usr/sbin/php-fpm8.3", "", "/etc/php/8.3/fpm/php-fpm.conf"},
		// Not read: systemd's prefixes, a relative program, quotes,
		// specifiers and variables, -d, options run together or joined to
		// their value, a missing value, a word that is no option, and
		// "=" after a flag.
		{"-" + fpm + " -c /a", "", "", ""},
		{"php-fpm -c /a", "", "", ""},
		{"/opt/plesk/php/8.3/sbin/../../8.2/sbin/php-fpm -c /a", "", "", ""},
		{fpm + ` -c "/a b/php.ini"`, "", "", ""},
		{fpm + " -c '/a'", "", "", ""},
		{fpm + " -c %h/php.ini", "", "", ""},
		{fpm + " -c $INI", "", "", ""},
		{fpm + " -c /a ; /bin/true", "", "", ""},
		{fpm + ` -c /a\ b`, "", "", ""},
		{fpm + " -d memory_limit=1G -c /a", "", "", ""},
		{fpm + " -nc /a", "", "", ""},
		{fpm + " -c/a/php.ini", "", "", ""},
		{fpm + " -c=/a/php.ini", "", "", ""},
		{fpm + " --fpm-config", "", "", ""},
		{fpm + " /a/php-fpm.conf", "", "", ""},
		{fpm + " -F=1", "", "", ""},
		{fpm + " -c " + strings.Repeat("/a", 4*maxPoolPath), "", "", ""},
	} {
		program, ini, config := execStart(c.command)
		if program != c.program || ini != c.ini || config != c.config {
			t.Errorf("%.80s: %q %q %q, want %q %q %q", c.command, program, ini, config, c.program, c.ini, c.config)
		}
	}
}
