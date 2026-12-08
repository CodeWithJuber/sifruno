package sitesource

import (
	"slices"
	"strings"
	"testing"
)

// The fixtures below mirror what the control panels that run nginx in
// front of Apache generate, from public sources only:
//
//   - Plesk in proxy mode: the generated nginx.conf a Plesk user posted
//     (talk.plesk.com/threads/nginx-not-handling-index-php-passed-to-apache-instead.343016/),
//     with Plesk's file layout (docs.plesk.com/en-US/obsidian/administrator-guide/web-servers/apache-and-nginx-web-servers-linux/apache-and-nginx-configuration-files.68678/)
//     and the site-preview location another post shows
//     (talk.plesk.com/threads/proxy-mode-off-bug-and-problems-with-nginx-config.340032/).
//     Plesk's Apache template is not public; its virtual hosts here hold
//     only the lines those pages name (ports 7080 and 7081, httpdocs).
//   - HestiaCP's nginx + Apache: its templates rendered for one site
//     (github.com/hestiacp/hestiacp, install/deb/templates/web/nginx/default.tpl
//     and default.stpl, install/deb/templates/web/apache2/php-fpm/default.tpl
//     and default.stpl, the ports in install/hst-install-debian.sh).
//   - DirectAdmin's nginx_apache: a generated user nginx.conf
//     (forum.directadmin.com/threads/custom-httpd-configuration-not-working-on-apache-nginx-combination.54720/),
//     the template's proxy_hide_header line
//     (forum.directadmin.com/threads/nginx-static-files.69253/) and a
//     generated httpd.conf (forum.directadmin.com/goto/post?id=306996).

const pleskNginx = `# configuration file /etc/nginx/plesk.conf.d/vhosts/example.com.conf:
#ATTENTION!
#
#DO NOT MODIFY THIS FILE BECAUSE IT WAS GENERATED AUTOMATICALLY,
#SO ALL YOUR CHANGES WILL BE LOST THE NEXT TIME THE FILE IS GENERATED.

server {
	listen 203.0.113.5:443 ssl http2;

	server_name example.com;
	server_name www.example.com;
	server_name ipv4.example.com;

	ssl_certificate             /usr/local/psa/var/certificates/cert-AbC123;
	ssl_certificate_key         /usr/local/psa/var/certificates/cert-AbC123;

	client_max_body_size 128m;

	proxy_read_timeout 600;

	root "/var/www/vhosts/example.com/httpdocs";
	access_log "/var/www/vhosts/system/example.com/logs/proxy_access_ssl_log";
	error_log "/var/www/vhosts/system/example.com/logs/proxy_error_log";

	location ^~ /plesk-site-preview/ {
		proxy_pass http://127.0.0.1:8880;
		proxy_set_header Host             plesk-site-preview.local;
		proxy_set_header X-Real-IP        $remote_addr;
		proxy_set_header X-Forwarded-For  $proxy_add_x_forwarded_for;
		proxy_cookie_domain plesk-site-preview.local $host;
		access_log off;
	}

	location / {
		proxy_pass https://203.0.113.5:7081;
		proxy_set_header Host             $host;
		proxy_set_header X-Real-IP        $remote_addr;
		proxy_set_header X-Forwarded-For  $proxy_add_x_forwarded_for;
		proxy_set_header X-Accel-Internal /internal-nginx-static-location;
		access_log off;
	}

	location /internal-nginx-static-location/ {
		alias /var/www/vhosts/example.com/httpdocs/;
		add_header X-Powered-By PleskLin;
		internal;
	}

	index index.html index.cgi index.pl index.php index.xhtml index.htm index.shtml;

	location ~ ^/(plesk-stat|webstat|webstat-ssl|ftpstat|anon_ftpstat|awstats-icon) {
		proxy_pass https://203.0.113.5:7081;
		proxy_set_header Host             $host;
		proxy_set_header X-Real-IP        $remote_addr;
		proxy_set_header X-Forwarded-For  $proxy_add_x_forwarded_for;
		proxy_set_header X-Accel-Internal /internal-nginx-static-location;
		access_log off;
	}

	location ~ ^/~(.+?)(/.*)?$ {
		proxy_pass https://203.0.113.5:7081;
		proxy_set_header Host             $host;
		proxy_set_header X-Real-IP        $remote_addr;
		proxy_set_header X-Forwarded-For  $proxy_add_x_forwarded_for;
		proxy_set_header X-Accel-Internal /internal-nginx-static-location;
		access_log off;
	}

	include "/var/www/vhosts/system/example.com/conf/vhost_nginx.conf";
}

server {
	listen 203.0.113.5:80;

	server_name example.com;
	server_name www.example.com;
	server_name ipv4.example.com;

	client_max_body_size 128m;

	proxy_read_timeout 600;

	root "/var/www/vhosts/example.com/httpdocs";
	access_log "/var/www/vhosts/system/example.com/logs/proxy_access_log";
	error_log "/var/www/vhosts/system/example.com/logs/proxy_error_log";

	location / {
		proxy_pass http://203.0.113.5:7080;
		proxy_set_header Host             $host;
		proxy_set_header X-Real-IP        $remote_addr;
		proxy_set_header X-Forwarded-For  $proxy_add_x_forwarded_for;
		proxy_set_header X-Accel-Internal /internal-nginx-static-location;
		access_log off;
	}

	location /internal-nginx-static-location/ {
		alias /var/www/vhosts/example.com/httpdocs/;
		add_header X-Powered-By PleskLin;
		internal;
	}

	index index.html index.cgi index.pl index.php index.xhtml index.htm index.shtml;

	include "/var/www/vhosts/system/example.com/conf/vhost_nginx.conf";
}

# configuration file /var/www/vhosts/system/example.com/conf/vhost_nginx.conf:
`

// pleskPHPByNginx is the location Plesk adds when nginx runs the site's
// PHP itself ("Process PHP by nginx", as the post above shows).
const pleskPHPByNginx = `
	location ~ \.php(/.*)?$ {
		fastcgi_split_path_info ^((?U).+\.php)(/?.+)$;
		fastcgi_param PATH_INFO $fastcgi_path_info;
		fastcgi_pass "unix:///var/www/vhosts/system/example.com/php-fpm.sock";
		include /etc/nginx/fastcgi.conf;
	}
`

const pleskApache = `<VirtualHost 203.0.113.5:7080 >
	ServerName "example.com"
	ServerAlias "www.example.com"
	ServerAlias "ipv4.example.com"
	UseCanonicalName Off
	DocumentRoot "/var/www/vhosts/example.com/httpdocs"
	CustomLog /var/www/vhosts/system/example.com/logs/access_log plesklog
	ErrorLog "/var/www/vhosts/system/example.com/logs/error_log"
	<IfModule mod_suexec.c>
		SuexecUserGroup "exampleuser" "psacln"
	</IfModule>
	<IfModule mod_proxy_fcgi.c>
		<Files ~ (\.php$)>
			SetHandler proxy:unix:///var/www/vhosts/system/example.com/php-fpm.sock|fcgi://127.0.0.1:9000
		</Files>
	</IfModule>
</VirtualHost>
<VirtualHost 203.0.113.5:7081 >
	ServerName "example.com"
	ServerAlias "www.example.com"
	ServerAlias "ipv4.example.com"
	UseCanonicalName Off
	DocumentRoot "/var/www/vhosts/example.com/httpdocs"
	SSLEngine on
	SSLCertificateFile /usr/local/psa/var/certificates/cert-AbC123
	<IfModule mod_proxy_fcgi.c>
		<Files ~ (\.php$)>
			SetHandler proxy:unix:///var/www/vhosts/system/example.com/php-fpm.sock|fcgi://127.0.0.1:9000
		</Files>
	</IfModule>
</VirtualHost>
`

// hestiaNginx is HestiaCP's default.tpl and default.stpl for example.com
// of the user admin on 203.0.113.10, with no custom file of the site's.
const hestiaNginx = `# configuration file /etc/nginx/conf.d/domains/example.com.conf:
#=========================================================================#
# Default Web Domain Template                                             #
# DO NOT MODIFY THIS FILE! CHANGES WILL BE LOST WHEN REBUILDING DOMAINS   #
# https://hestiacp.com/docs/server-administration/web-templates.html      #
#=========================================================================#

server {
	listen      203.0.113.10:80;
	server_name example.com www.example.com;
	error_log   /var/log/apache2/domains/example.com.error.log error;

	include /home/admin/conf/web/example.com/nginx.forcessl.conf*;

	location ~ /\.(?!well-known\/|file) {
		deny all;
		return 404;
	}

	location / {
		proxy_pass http://203.0.113.10:8080;

		location ~* ^.+\.(css|htm|html|js|mjs|json|xml|apng|avif|bmp|cur|gif|ico|jfif|jpg|jpeg|pjp|pjpeg|png|svg|tif|tiff|webp|otf|ttf|woff|woff2|pdf)$ {
			try_files  $uri @fallback;

			root       /home/admin/web/example.com/public_html;
			access_log /var/log/apache2/domains/example.com.log combined;
			access_log /var/log/apache2/domains/example.com.bytes bytes;

			expires    max;
		}
	}

	location @fallback {
		proxy_pass http://203.0.113.10:8080;
	}

	location /error/ {
		alias /home/admin/web/example.com/document_errors/;
	}

	include /home/admin/conf/web/example.com/nginx.conf_*;
}

# configuration file /etc/nginx/conf.d/domains/example.com.ssl.conf:
server {
	listen      203.0.113.10:443 ssl;
	server_name example.com www.example.com;
	error_log   /var/log/apache2/domains/example.com.error.log error;

	ssl_certificate     /home/admin/conf/web/example.com/ssl/example.com.pem;
	ssl_certificate_key /home/admin/conf/web/example.com/ssl/example.com.key;
	#Commented out ssl_stapling directives due to Lets Encrypt ending OCSP support in 2025
	#ssl_stapling        on;
	#ssl_stapling_verify on;

	# TLS 1.3 0-RTT anti-replay
	if ($anti_replay = 307) { return 307 https://$host$request_uri; }
	if ($anti_replay = 425) { return 425; }

	include /home/admin/conf/web/example.com/nginx.hsts.conf*;

	location ~ /\.(?!well-known\/|file) {
		deny all;
		return 404;
	}

	location / {
		proxy_ssl_server_name on;
		proxy_ssl_name $host;
		proxy_pass https://203.0.113.10:8443;

		location ~* ^.+\.(css|htm|html|js|mjs|json|xml|apng|avif|bmp|cur|gif|ico|jfif|jpg|jpeg|pjp|pjpeg|png|svg|tif|tiff|webp|otf|ttf|woff|woff2|pdf)$ {
			try_files  $uri @fallback;

			root       /home/admin/web/example.com/public_html;
			access_log /var/log/apache2/domains/example.com.log combined;
			access_log /var/log/apache2/domains/example.com.bytes bytes;

			expires    max;
		}
	}

	location @fallback {
		proxy_ssl_server_name on;
		proxy_ssl_name $host;
		proxy_pass https://203.0.113.10:8443;
	}

	location /error/ {
		alias /home/admin/web/example.com/document_errors/;
	}

	proxy_hide_header Upgrade;

	include /home/admin/conf/web/example.com/nginx.ssl.conf_*;
}
`

// hestiaForceSSL is the file "Enable automatic HTTPS redirection" writes
// (bin/v-add-web-domain-ssl-force).
const hestiaForceSSL = `
# configuration file /home/admin/conf/web/example.com/nginx.forcessl.conf:
return 301 https://$host$request_uri;
`

const hestiaApache = `#=========================================================================#
# Default Web Domain Template                                             #
# DO NOT MODIFY THIS FILE! CHANGES WILL BE LOST WHEN REBUILDING DOMAINS   #
# https://hestiacp.com/docs/server-administration/web-templates.html      #
#=========================================================================#

<VirtualHost 203.0.113.10:8080>

    ServerName example.com
    ServerAlias www.example.com
    ServerAdmin info@example.com
    DocumentRoot /home/admin/web/example.com/public_html
    ScriptAlias /cgi-bin/ /home/admin/web/example.com/cgi-bin/
    Alias /vstats/ /home/admin/web/example.com/stats/
    Alias /error/ /home/admin/web/example.com/document_errors/
    #SuexecUserGroup admin admin
    CustomLog /var/log/apache2/domains/example.com.bytes bytes
    CustomLog /var/log/apache2/domains/example.com.log combined
    ErrorLog /var/log/apache2/domains/example.com.error.log

    IncludeOptional /home/admin/conf/web/example.com/apache2.forcessl.conf*

    <Directory /home/admin/web/example.com/stats>
        AllowOverride All
    </Directory>
    <Directory /home/admin/web/example.com/public_html>
        AllowOverride All
        Options +Includes -Indexes +ExecCGI
    </Directory>

    <FilesMatch \.php$>
        SetHandler "proxy:unix:/run/php/php8.2-fpm-example.com.sock|fcgi://localhost"
    </FilesMatch>
    SetEnvIf Authorization .+ HTTP_AUTHORIZATION=$0

    IncludeOptional /home/admin/conf/web/example.com/apache2.conf_*
    IncludeOptional /etc/apache2/conf.d/*.inc
</VirtualHost>
`

const hestiaApacheSSL = `<VirtualHost 203.0.113.10:8443>

    ServerName example.com
    ServerAlias www.example.com
    ServerAdmin info@example.com
    DocumentRoot /home/admin/web/example.com/public_html
    ScriptAlias /cgi-bin/ /home/admin/web/example.com/cgi-bin/
    Alias /vstats/ /home/admin/web/example.com/stats/
    Alias /error/ /home/admin/web/example.com/document_errors/
    #SuexecUserGroup admin admin
    CustomLog /var/log/apache2/domains/example.com.bytes bytes
    CustomLog /var/log/apache2/domains/example.com.log combined
    ErrorLog /var/log/apache2/domains/example.com.error.log
    <Directory /home/admin/web/example.com/stats>
        AllowOverride All
    </Directory>
    <Directory /home/admin/web/example.com/public_html>
        AllowOverride All
        SSLRequireSSL
        Options +Includes -Indexes +ExecCGI
	</Directory>
    SSLEngine on
    SSLVerifyClient none
    SSLCertificateFile /home/admin/conf/web/example.com/ssl/example.com.crt
    SSLCertificateKeyFile /home/admin/conf/web/example.com/ssl/example.com.key
    SSLCertificateChainFile /home/admin/conf/web/example.com/ssl/example.com.ca

    <FilesMatch \.php$>
        SetHandler "proxy:unix:/run/php/php8.2-fpm-example.com.sock|fcgi://localhost"
    </FilesMatch>
    SetEnvIf Authorization .+ HTTP_AUTHORIZATION=$0

    IncludeOptional /home/admin/conf/web/example.com/apache2.ssl.conf_*
    IncludeOptional /etc/apache2/conf.d/*.inc
</VirtualHost>
`

const directAdminNginx = `# configuration file /usr/local/directadmin/data/users/fred/nginx.conf:
# Auto generated nginx config file by DirectAdmin version 1.51.3
# Modifying this file is not recommended as any changes you make will be
# overwritten when the user makes any changes to their website

server
{
	listen 203.0.113.20:80;
	server_name example.com www.example.com ;
	access_log /var/log/nginx/domains/example.com.log;
	access_log /var/log/nginx/domains/example.com.bytes bytes;
	error_log /var/log/nginx/domains/example.com.error.log;
	root /home/fred/domains/example.com/public_html;
	index index.php index.html index.htm;
	include /usr/local/directadmin/data/users/fred/nginx_php.conf;
	location /
	{
		# access_log off;
		proxy_buffering off;
		proxy_pass http://203.0.113.20:8080;
		proxy_set_header X-Client-IP      $remote_addr;
		proxy_set_header X-Accel-Internal /nginx_static_files;
		proxy_set_header Host             $host;
		proxy_set_header X-Forwarded-For  $proxy_add_x_forwarded_for;
		proxy_hide_header Upgrade;
	}
	location /nginx_static_files/
	{
		# access_log  /var/log/nginx/access_log_proxy;
		alias       /home/fred/domains/example.com/public_html/;
		internal;
	}
	include /etc/nginx/webapps.conf;
}

server
{
	listen 203.0.113.20:443 ssl;
	server_name example.com www.example.com ;
	access_log /var/log/nginx/domains/example.com.log;
	access_log /var/log/nginx/domains/example.com.bytes bytes;
	error_log /var/log/nginx/domains/example.com.error.log;
	root /home/fred/domains/example.com/public_html;
	index index.php index.html index.htm;
	ssl on;
	ssl_certificate /usr/local/directadmin/data/users/fred/domains/example.com.cert.combined;
	ssl_certificate_key /usr/local/directadmin/data/users/fred/domains/example.com.key;
	include /usr/local/directadmin/data/users/fred/nginx_php.conf;
	location /
	{
		# access_log off;
		proxy_buffering off;
		proxy_pass https://203.0.113.20:8081;
		proxy_set_header X-Client-IP      $remote_addr;
		proxy_set_header X-Accel-Internal /nginx_static_files;
		proxy_set_header Host             $host;
		proxy_set_header X-Forwarded-For  $proxy_add_x_forwarded_for;
		proxy_hide_header Upgrade;
	}
	location /nginx_static_files/
	{
		# access_log  /var/log/nginx/access_log_proxy;
		alias       /home/fred/domains/example.com/public_html/;
		internal;
	}
	include /etc/nginx/webapps.ssl.conf;
}

# configuration file /usr/local/directadmin/data/users/fred/nginx_php.conf:
`

const directAdminApache = `# Auto generated apache config file by DirectAdmin version 1.59.5
<VirtualHost 203.0.113.20:8080 127.0.0.1:8080 >
	ServerName www.example.com
	ServerAlias www.example.com example.com
	ServerAdmin webmaster@example.com
	DocumentRoot /home/fred/domains/example.com/public_html
	UseCanonicalName OFF
	<IfModule !mod_ruid2.c>
		SuexecUserGroup fred fred
	</IfModule>
	CustomLog /var/log/httpd/domains/example.com.bytes bytes
	CustomLog /var/log/httpd/domains/example.com.log combined
	ErrorLog /var/log/httpd/domains/example.com.error.log
	<Directory /home/fred/domains/example.com/public_html>
		AllowOverride AuthConfig FileInfo Indexes Limit Options=Indexes,IncludesNOEXEC,MultiViews,SymLinksIfOwnerMatch,FollowSymLinks,None
		Options -ExecCGI -Includes +IncludesNOEXEC
		<FilesMatch "\.(inc|php|phtml|phps|php82)$">
			<If "-f %{REQUEST_FILENAME}">
				#ProxyErrorOverride on
				AddHandler "proxy:unix:/usr/local/php82/sockets/fred.sock|fcgi://localhost" .inc .php .phtml .php82
			</If>
		</FilesMatch>
	</Directory>
</VirtualHost>
<VirtualHost 203.0.113.20:8081 127.0.0.1:8081 >
	SSLEngine on
	SSLCertificateFile /usr/local/directadmin/data/users/fred/domains/example.com.cert.combined
	SSLCertificateKeyFile /usr/local/directadmin/data/users/fred/domains/example.com.key
	SSLCACertificateFile /usr/local/directadmin/data/users/fred/domains/example.com.cacert
	ServerName www.example.com
	ServerAlias www.example.com example.com
	ServerAdmin webmaster@example.com
	DocumentRoot /home/fred/domains/example.com/public_html
	UseCanonicalName OFF
	<IfModule !mod_ruid2.c>
		SuexecUserGroup fred fred
	</IfModule>
	CustomLog /var/log/httpd/domains/example.com.bytes bytes
	CustomLog /var/log/httpd/domains/example.com.log combined
	ErrorLog /var/log/httpd/domains/example.com.error.log
	<Directory /home/fred/domains/example.com/public_html>
		AllowOverride AuthConfig FileInfo Indexes Limit Options=Indexes,IncludesNOEXEC,MultiViews,SymLinksIfOwnerMatch,FollowSymLinks,None
		Options -ExecCGI -Includes +IncludesNOEXEC
		<FilesMatch "\.(inc|php|phtml|phps|php82)$">
			<If "-f %{REQUEST_FILENAME}">
				#ProxyErrorOverride on
				AddHandler "proxy:unix:/usr/local/php82/sockets/fred.sock|fcgi://localhost" .inc .php .phtml .php82
			</If>
		</FilesMatch>
	</Directory>
</VirtualHost>
`

// frontSites reads an nginx -T dump and Apache files (name, text pairs)
// as ServerSites does.
func frontSites(t *testing.T, dump string, apache ...string) []ServerSite {
	t.Helper()
	files, err := ParseNginxDump([]byte(dump))
	if err != nil {
		t.Fatal(err)
	}
	var vhosts []ApacheSite
	for i := 0; i+1 < len(apache); i += 2 {
		sites, err := ParseApache(apache[i], []byte(apache[i+1]))
		if err != nil {
			t.Fatal(err)
		}
		vhosts = append(vhosts, sites...)
	}
	return ServerSites(files, vhosts, nil)
}

// carried checks a site nginx passes on to Apache moves as Apache's.
func carried(t *testing.T, sites []ServerSite, root, where string, tls TLSFiles) ServerSite {
	t.Helper()
	if len(sites) != 1 {
		t.Fatalf("sites = %+v", sites)
	}
	s := sites[0]
	if !s.Movable() || len(s.Refused) != 0 {
		t.Fatalf("not movable: %s", items(s.Refused))
	}
	if s.Domain != "example.com" || !s.WWW || s.Server != "apache" || s.DocRoot != root || s.Where != where || s.TLS == nil || *s.TLS != tls {
		t.Fatalf("site = %+v %+v", s, s.TLS)
	}
	if !strings.Contains(items(s.Notes), "nginx in front of Apache is not carried: OpenLiteSpeed serves the website itself, from Apache's folder and with its .htaccess files.") {
		t.Fatalf("the front note is missing:\n%s", items(s.Notes))
	}
	return s
}

func hasItems(t *testing.T, list, want []string) {
	t.Helper()
	text := strings.Join(list, "\n")
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("lacks %q:\n%s", w, text)
		}
	}
}

func lines(list []ServerSite) []string {
	var out []string
	for _, s := range list {
		out = append(out, strings.Split(items(s.Refused), "\n")...)
	}
	return out
}

func TestPleskProxyModeMovesAsApachesSite(t *testing.T) {
	sites := frontSites(t, pleskNginx, "/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf", pleskApache)
	s := carried(t, sites, "/var/www/vhosts/example.com/httpdocs", "/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf line 1",
		TLSFiles{Certificate: "/usr/local/psa/var/certificates/cert-AbC123", Key: "/usr/local/psa/var/certificates/cert-AbC123"})
	if !slices.Equal(s.Aliases, []string{"ipv4.example.com"}) || s.PHPPass != "proxy:unix:///var/www/vhosts/system/example.com/php-fpm.sock|fcgi://127.0.0.1:9000" {
		t.Fatalf("site = %+v", s)
	}
	hasItems(t, strings.Split(items(s.Notes), "\n"), []string{
		"example.com.conf line 24: location ^~ /plesk-site-preview/: Plesk's site preview, a page of the old server's panel, is not carried.",
		"example.com.conf line 16: client_max_body_size: client_max_body_size is not carried",
		"example.com.conf line 44: add_header: Extra response headers (add_header) are not carried.",
	})
}

// Plesk's template names the certificate's CA file in
// ssl_client_certificate (nginxDomainVirtualHost.php); without
// ssl_verify_client nginx asks no visitor for a certificate, so the site
// still moves.
func TestPleskWithACAFileMovesAsApachesSite(t *testing.T) {
	ca := "\tssl_certificate_key         /usr/local/psa/var/certificates/cert-AbC123;\n\tssl_client_certificate      /usr/local/psa/var/certificates/cert-XyZ789;\n"
	dump := strings.Replace(pleskNginx, "\tssl_certificate_key         /usr/local/psa/var/certificates/cert-AbC123;\n", ca, 1)
	if dump == pleskNginx {
		t.Fatal("the fixture has no ssl_certificate_key line to follow")
	}
	sites := frontSites(t, dump, "/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf", pleskApache)
	carried(t, sites, "/var/www/vhosts/example.com/httpdocs", "/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf line 1",
		TLSFiles{Certificate: "/usr/local/psa/var/certificates/cert-AbC123", Key: "/usr/local/psa/var/certificates/cert-AbC123"})
	if strings.Contains(strings.Join(lines(sites), "\n"), "ssl_client_certificate") {
		t.Fatalf("ssl_client_certificate refused: %v", lines(sites))
	}

	verify := strings.Replace(dump, ca, ca+"\tssl_verify_client           on;\n", 1)
	sites = frontSites(t, verify, "/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf", pleskApache)
	if len(sites) != 1 || sites[0].Movable() {
		t.Fatalf("a site that asks visitors for a certificate moved: %+v", sites)
	}
	hasItems(t, lines(sites), []string{"example.com.conf line 16: ssl_verify_client: Sifruno does not know what this line did in front of Apache"})
}

func TestPleskWithPHPByNginxIsRefused(t *testing.T) {
	dump := strings.Replace(pleskNginx, "\tindex index.html index.cgi index.pl index.php index.xhtml index.htm index.shtml;\n\n\tlocation ~ ^/(plesk-stat", pleskPHPByNginx+"\n\tlocation ~ ^/(plesk-stat", 1)
	sites := frontSites(t, dump, "/etc/httpd/conf/plesk.conf.d/vhosts/example.com.conf", pleskApache)
	if len(sites) != 1 || sites[0].Movable() {
		t.Fatalf("sites = %+v", sites)
	}
	hasItems(t, lines(sites), []string{`example.com.conf line 52: fastcgi_pass: nginx handed these requests to unix:///var/www/vhosts/system/example.com/php-fpm.sock itself (PHP-FPM or another program) instead of passing them to Apache`})
}

func TestHestiaCPMovesAsApachesSite(t *testing.T) {
	sites := frontSites(t, hestiaNginx, "/etc/apache2/conf.d/domains/example.com.conf", hestiaApache, "/etc/apache2/conf.d/domains/example.com.ssl.conf", hestiaApacheSSL)
	s := carried(t, sites, "/home/admin/web/example.com/public_html", "/etc/apache2/conf.d/domains/example.com.conf line 7",
		TLSFiles{Certificate: "/home/admin/conf/web/example.com/ssl/example.com.pem", Key: "/home/admin/conf/web/example.com/ssl/example.com.key"})
	if s.PHPSource != "php8.2-fpm" || s.PHPPass != `proxy:unix:/run/php/php8.2-fpm-example.com.sock|fcgi://localhost` || len(s.Aliases) != 0 {
		t.Fatalf("site = %+v", s)
	}
	notes := items(s.Notes)
	hasItems(t, strings.Split(notes, "\n"), []string{
		"domains/example.com.conf line 29: expires: Cache lifetimes for files (expires) are not carried",
		"domains/example.com.conf line 38: location /error/: the old server's panel served its own pages there (statistics or error pages) from /home/admin/web/example.com/document_errors/; they are not carried",
		"domains/example.com.conf line 13: ScriptAlias /cgi-bin/: CGI scripts are not carried",
		"domains/example.com.conf line 14: Alias /vstats/: the old server's panel served its own pages there",
	})
	// OpenLiteSpeed closes every hidden name here too (olsweb's
	// denyRules), so HestiaCP's location for them carries as it is.
	if strings.Contains(notes, "hidden") || strings.Contains(items(s.Refused), "hidden") {
		t.Errorf("the hidden-file location is judged: %s", notes)
	}
	if strings.Contains(notes, "sent every http request to https") {
		t.Fatalf("a redirect nobody made:\n%s", notes)
	}
}

func TestHestiaCPWithHTTPSRedirectionMovesWithItsNote(t *testing.T) {
	sites := frontSites(t, hestiaNginx+hestiaForceSSL, "/etc/apache2/conf.d/domains/example.com.conf", hestiaApache, "/etc/apache2/conf.d/domains/example.com.ssl.conf", hestiaApacheSSL)
	s := carried(t, sites, "/home/admin/web/example.com/public_html", "/etc/apache2/conf.d/domains/example.com.conf line 7",
		TLSFiles{Certificate: "/home/admin/conf/web/example.com/ssl/example.com.pem", Key: "/home/admin/conf/web/example.com/ssl/example.com.key"})
	hasItems(t, strings.Split(items(s.Notes), "\n"), []string{"nginx.forcessl.conf line 1: The old server sent every http request to https."})
}

func TestHestiaCPCustomNginxLinesAreJudged(t *testing.T) {
	custom := "\n# configuration file /home/admin/conf/web/example.com/nginx.conf_redirects:\nlocation = /old { return 301 /new; }\ngzip on;\n"
	sites := frontSites(t, hestiaNginx+custom, "/etc/apache2/conf.d/domains/example.com.conf", hestiaApache, "/etc/apache2/conf.d/domains/example.com.ssl.conf", hestiaApacheSSL)
	if len(sites) != 1 || sites[0].Movable() {
		t.Fatalf("sites = %+v", sites)
	}
	hasItems(t, lines(sites), []string{"nginx.conf_redirects line 1: return: nginx answered these requests itself (a redirect or a status of its own) before Apache saw them, so moving only Apache's website would change the website."})
	hasItems(t, strings.Split(items(sites[0].Notes), "\n"), []string{"nginx.conf_redirects line 2: gzip: Compression settings (gzip) are not carried"})
}

func TestDirectAdminNginxApacheMovesAsApachesSite(t *testing.T) {
	sites := frontSites(t, directAdminNginx, "/usr/local/directadmin/data/users/fred/httpd.conf", directAdminApache)
	s := carried(t, sites, "/home/fred/domains/example.com/public_html", "/usr/local/directadmin/data/users/fred/httpd.conf line 2",
		TLSFiles{Certificate: "/usr/local/directadmin/data/users/fred/domains/example.com.cert.combined", Key: "/usr/local/directadmin/data/users/fred/domains/example.com.key"})
	if s.PHPSource != "php8.2-fpm" || !strings.HasPrefix(s.PHPPass, "proxy:unix:/usr/local/php82/sockets/fred.sock|fcgi://localhost") {
		t.Fatalf("site = %+v", s)
	}
	hasItems(t, strings.Split(items(s.Notes), "\n"), []string{"users/fred/nginx.conf line 32: include: DirectAdmin's own applications (phpMyAdmin, webmail)"})
}

// frontPair is one site nginx passes on to Apache, with the given lines
// in nginx's block and proxy_pass target.
func frontPair(t *testing.T, target, extra string) ServerSite {
	t.Helper()
	dump := "# configuration file /etc/nginx/conf.d/shop.conf:\nserver {\n listen 80;\n server_name shop.example.com;\n root /var/www/shop;\n location / {\n  proxy_pass " + target + ";\n  proxy_set_header Host $host;\n }\n" + extra + "}\n"
	sites := frontSites(t, dump, "/etc/httpd/conf.d/shop.conf", "<VirtualHost *:8080>\nServerName shop.example.com\nDocumentRoot /var/www/shop\n</VirtualHost>\n")
	if len(sites) != 1 {
		t.Fatalf("sites = %+v", sites)
	}
	return sites[0]
}

func TestLinesNginxAnsweredInFrontAreRefused(t *testing.T) {
	for _, tc := range []struct{ name, target, extra, want string }{
		{"return", "http://127.0.0.1:8080", " location /old/ { return 301 /new/; }\n", "shop.conf line 9: return: nginx answered these requests itself"},
		{"rewrite", "http://127.0.0.1:8080", " rewrite ^/a$ /b last;\n", "shop.conf line 9: rewrite: nginx rewrote these requests before Apache saw them"},
		{"deny", "http://127.0.0.1:8080", " location /admin/ { allow 192.0.2.1; deny all; proxy_pass http://127.0.0.1:8080; }\n", "shop.conf line 9: allow: nginx let only some addresses in before Apache saw these requests; moving only Apache's website would open the folder to everyone."},
		{"auth", "http://127.0.0.1:8080", " location /staff/ { auth_basic \"Staff\"; proxy_pass http://127.0.0.1:8080; }\n", "shop.conf line 9: auth_basic: nginx asked for a password"},
		{"another root", "http://127.0.0.1:8080", " location /media/ { root /var/www/media; }\n", "shop.conf line 9: root: nginx served this website's files from /var/www/media itself, not from Apache's folder /var/www/shop"},
		{"elsewhere", "http://127.0.0.1:8080", " location /api/ { proxy_pass http://127.0.0.1:3000; }\n", "shop.conf line 9: proxy_pass: nginx passed these requests on to http://127.0.0.1:3000, not to the website's Apache"},
		{"PHP by nginx", "http://127.0.0.1:8080", " location ~ \\.php$ { fastcgi_pass unix:/run/php-fpm/www.sock; include fastcgi_params; }\n", "shop.conf line 9: fastcgi_pass: nginx handed these requests to unix:/run/php-fpm/www.sock itself"},
		{"another name", "http://127.0.0.1:8080", " location /blog/ { proxy_pass http://127.0.0.1:8080; proxy_set_header Host blog.example.net; }\n", "shop.conf line 9: proxy_set_header: nginx passed these requests to Apache under another name (blog.example.net)"},
		{"error page", "http://127.0.0.1:8080", " error_page 404 /404.html;\n", "shop.conf line 9: error_page: nginx answered errors with a page of its own"},
		{"no vhost at the port", "http://127.0.0.1:9000", "", "shop.conf line 6: proxy_pass: nginx passes the requests for shop.example.com on to 127.0.0.1:9000, where no Apache virtual host for it listens (they listen on *:8080), so another program answers them."},
		{"upstream", "http://backend", "", "shop.conf line 6: proxy_pass: nginx passes the requests for shop.example.com on to http://backend, which is a name (an upstream group or a host), not an address"},
		{"variable", "http://$backend:8080", "", "shop.conf line 6: proxy_pass: nginx passes the requests for shop.example.com on to http://$backend:8080, which is a variable"},
		{"unknown include", "http://127.0.0.1:8080", " include /etc/nginx/snippets/extra.conf;\n", "shop.conf line 9: include: the file it names was not read"},
	} {
		s := frontPair(t, tc.target, tc.extra)
		if s.Movable() || !strings.Contains(items(s.Refused), tc.want) {
			t.Errorf("%s: refusals lack %q:\n%s", tc.name, tc.want, items(s.Refused))
		}
		// One proxy_pass line is refused once, by its clearest text.
		if n := strings.Count(items(s.Refused), "proxy_pass: "); n > 1 {
			t.Errorf("%s: proxy_pass refused %d times:\n%s", tc.name, n, items(s.Refused))
		}
	}
	// The same pair with nothing nginx answers itself moves.
	if s := frontPair(t, "http://127.0.0.1:8080", " gzip on;\n expires 7d;\n"); !s.Movable() || s.Server != "apache" {
		t.Fatalf("plain pair: %+v", s)
	}
}

func TestNginxServingItselfBesideApacheIsStillRefused(t *testing.T) {
	sites := frontSites(t, "# configuration file /etc/nginx/conf.d/x.conf:\nserver { listen 80; server_name shop.example.com; root /var/www/shop; location / { try_files $uri $uri/ /index.php?$args; } }\n",
		"/etc/httpd/conf.d/shop.conf", "<VirtualHost *:8080>\nServerName shop.example.com\nDocumentRoot /var/www/shop\n</VirtualHost>\n")
	if len(sites) != 1 || sites[0].Movable() || !strings.Contains(items(sites[0].Refused), "Both nginx (/etc/nginx/conf.d/x.conf line 1) and Apache (/etc/httpd/conf.d/shop.conf line 1) name shop.example.com, and nginx does not pass the website's requests on to that Apache virtual host") {
		t.Fatalf("sites = %+v", sites)
	}
}

func TestHTTPToHTTPSBlockBesideAFrontBlockIsANote(t *testing.T) {
	dump := "# configuration file /etc/nginx/conf.d/shop.conf:\n" +
		"server { listen 80; server_name shop.example.com www.shop.example.com; return 301 https://$host$request_uri; }\n" +
		"server { listen 443 ssl; server_name shop.example.com www.shop.example.com; ssl_certificate /etc/letsencrypt/live/shop.example.com/fullchain.pem; ssl_certificate_key /etc/letsencrypt/live/shop.example.com/privkey.pem;\n" +
		" location / { proxy_pass http://localhost:8080; proxy_set_header X-Forwarded-Proto https; } }\n"
	sites := frontSites(t, dump, "/etc/httpd/conf.d/shop.conf", "<VirtualHost 127.0.0.1:8080>\nServerName shop.example.com\nServerAlias www.shop.example.com\nDocumentRoot /var/www/shop\n</VirtualHost>\n")
	if len(sites) != 1 {
		t.Fatalf("sites = %+v", sites)
	}
	s := sites[0]
	if !s.Movable() || s.Server != "apache" || !s.WWW || s.TLS == nil || s.TLS.Certificate != "/etc/letsencrypt/live/shop.example.com/fullchain.pem" || !strings.Contains(items(s.Notes), "shop.conf line 1: The old server sent every http request to https.") {
		t.Fatalf("site = %+v\n%s", s, items(s.Refused))
	}
}

func TestApacheAddressesMatchWhereNginxPasses(t *testing.T) {
	for _, tc := range []struct {
		address, host string
		port          int
		want          bool
	}{
		{"*:7080", "203.0.113.5", 7080, true},
		{"*:7080", "203.0.113.5", 7081, false},
		{"203.0.113.5:7080", "203.0.113.5", 7080, true},
		{"203.0.113.6:7080", "203.0.113.5", 7080, false},
		{"_default_:8443", "127.0.0.1", 8443, true},
		{"[::]:8080", "127.0.0.1", 8080, true},
		{"[2001:db8::1]:8080", "[2001:db8:0::1]", 8080, true},
		{"127.0.0.1:8080", "localhost", 8080, true},
		{"localhost:8080", "127.0.0.1", 8080, true},
		{"203.0.113.5:8080", "localhost", 8080, false},
		{"203.0.113.5:8080", "0.0.0.0", 8080, true},
		{"203.0.113.5", "203.0.113.5", 8080, true},
		{"*:*", "203.0.113.5", 8080, true},
	} {
		if got := listensAt(tc.address, tc.host, tc.port); got != tc.want {
			t.Errorf("%s for %s:%d: %v", tc.address, tc.host, tc.port, got)
		}
	}
	sites, err := ParseApache("/etc/httpd/conf.d/x.conf", []byte("<VirtualHost 203.0.113.20:8080 127.0.0.1:8080 >\nServerName x.example.com\n</VirtualHost>\n<VirtualHost [::]:8080 _DEFAULT_:8443>\nServerName y.example.com\n</VirtualHost>\n"))
	if err != nil || len(sites) != 2 || !slices.Equal(sites[0].Addresses, []string{"203.0.113.20:8080", "127.0.0.1:8080"}) || !slices.Equal(sites[1].Addresses, []string{"[::]:8080", "_default_:8443"}) {
		t.Fatalf("%+v %v", sites, err)
	}
}

func TestPanelLinesOfApacheVirtualHosts(t *testing.T) {
	text := "<VirtualHost *:8080>\nServerName x.example.com\nDocumentRoot /home/u/web/x.example.com/public_html\n" +
		"Alias /files/ /srv/files/\n" +
		"SetEnvIf User-Agent bot BOT\n" +
		"SSLVerifyClient require\n" +
		"<If \"%{HTTP_HOST} == 'a'\">\nRequire all denied\n</If>\n" +
		"Alias /error/ /home/u/web/x.example.com/document_errors/\n" +
		"SetEnvIf Authorization \"(.*)\" HTTP_AUTHORIZATION=$1\n" +
		"</VirtualHost>\n"
	sites, err := ParseApache("/etc/httpd/conf.d/x.conf", []byte(text))
	if err != nil || len(sites) != 1 {
		t.Fatalf("%+v %v", sites, err)
	}
	hasItems(t, strings.Split(items(sites[0].Refused), "\n"), []string{
		"x.conf line 4: Alias: Sifruno does not convert this line",
		"x.conf line 5: SetEnvIf: Sifruno does not convert this line",
		"x.conf line 6: SSLVerifyClient: certificates asked of visitors are not converted",
		"x.conf line 7: <If>: Sifruno does not convert this section",
	})
	if len(sites[0].Refused) != 4 || len(sites[0].Notes) != 1 {
		t.Fatalf("refused %s\nnotes %s", items(sites[0].Refused), items(sites[0].Notes))
	}
}
