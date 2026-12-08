#!/usr/bin/env bash
# Proof: a website a hosting panel's nginx passes on to Apache moves as
# Apache's site, with the PHP settings of the domain's own PHP-FPM pool read
# from the folder Plesk keeps it in; and every hidden name HestiaCP's nginx
# closes stays closed here. Run as root in a throwaway Ubuntu 24.04
# container or VM with nginx, apache2, php8.3-fpm, rsync, curl, python3 and
# Go installed, and neither nginx nor Apache running, from the repository
# root:
#   bash docs/proofs/server-panel-servers/run.sh /path/to/empty/work/dir
# It writes Plesk's folders (/var/www/vhosts, /opt/plesk/php/8.3,
# /etc/nginx/plesk.conf.d, /etc/apache2/plesk.conf.d) and one file in each
# web server's own folder that includes them, moves nginx's default site
# aside, enables Apache's proxy_fcgi, starts the system nginx and Apache and
# its own PHP-FPM, and a second nginx serving /var/www/sifruno-hestia-proof,
# copies two test files into the repository for the run, and undoes all of
# it at the end.
set -euo pipefail
work=$(realpath -m "${1:?a work folder}")
proof=$PWD/docs/proofs/server-panel-servers
D=example.test
SYS=/var/www/vhosts/system/$D
ROOT=/var/www/vhosts/$D/httpdocs
POOL=/opt/plesk/php/8.3/etc/php-fpm.d/$D.conf
NGINX_PSA=/etc/nginx/conf.d/zz010_psa_nginx.conf
APACHE_PSA=/etc/apache2/conf-enabled/zz010_psa_httpd.conf
for p in /var/www/vhosts /var/www/sifruno-hestia-proof /opt/plesk /etc/nginx/plesk.conf.d /etc/apache2/plesk.conf.d $NGINX_PSA $APACHE_PSA; do
  if [ -e "$p" ]; then echo "$p is there already: run this on a throwaway machine" >&2; exit 1; fi
done
if pgrep -x nginx >/dev/null || pgrep -x apache2 >/dev/null; then echo "nginx or Apache is running already" >&2; exit 1; fi
had_proxy=no; [ -e /etc/apache2/mods-enabled/proxy.load ] && had_proxy=yes
had_fcgi=no; [ -e /etc/apache2/mods-enabled/proxy_fcgi.load ] && had_fcgi=yes
had_default=no; [ -L /etc/nginx/sites-enabled/default ] && had_default=yes
mkdir -p "$work"
cleanup() {
  set +e
  rm -f internal/hostaccounts/zz_proof_linux_test.go internal/olsweb/zz_proof_test.go
  nginx -s quit >/dev/null 2>&1
  apache2ctl -k stop >/dev/null 2>&1
  for pid in "$work/fpm.pid" "$work/hestia-nginx.pid"; do
    if [ -f "$pid" ]; then kill -QUIT "$(cat "$pid")" 2>/dev/null; fi
  done
  sleep 1
  rm -rf /var/www/vhosts /var/www/sifruno-hestia-proof /opt/plesk /etc/nginx/plesk.conf.d /etc/apache2/plesk.conf.d $NGINX_PSA $APACHE_PSA
  if [ $had_default = yes ] && [ -L "$work/nginx-default" ]; then mv "$work/nginx-default" /etc/nginx/sites-enabled/default; fi
  if [ $had_fcgi = no ]; then a2dismod -q proxy_fcgi >/dev/null; fi
  if [ $had_proxy = no ]; then a2dismod -q -f proxy >/dev/null; fi
}
trap cleanup EXIT

say() { printf '%s\n' "$*"; }
check() { if [ "$1" = "$2" ]; then say "PASS  $3"; else say "FAIL  $3 (got $1, want $2)"; fi; }
live() { python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$1" "$2"; }

say "## 1. The old server, laid out as Plesk lays out a domain in proxy mode"
say "# nginx answers the visitor and passes every request on to Apache on 127.0.0.1:7080; Apache"
say "# hands .php files to the domain's own PHP-FPM pool through the socket Plesk names in its"
say "# prefix folder. The folders, file names, the pool's prefix and socket and the virtual hosts'"
say "# shape are Plesk's (docs.plesk.com, and the generated nginx.conf in internal/sitesource/front_test.go);"
say "# the PHP lines in the pool are this proof's. nginx listens on 127.0.0.1:8098 here, not :80."
nginx -v 2>&1 | sed 's/^/  /'
apache2 -v | sed -n 1p | sed 's/^/  /'
php-fpm8.3 -v | sed -n 1p | sed 's/^/  /'
mkdir -p $ROOT $SYS/conf $SYS/logs /opt/plesk/php/8.3/etc/php-fpm.d /opt/plesk/php/8.3/sbin /etc/nginx/plesk.conf.d/vhosts /etc/apache2/plesk.conf.d/vhosts
ln -s /usr/sbin/php-fpm8.3 /opt/plesk/php/8.3/sbin/php-fpm
: > $SYS/conf/vhost_nginx.conf
cat > $ROOT/index.php <<'PHP'
<?php
header('Content-Type: application/json');
$out = ['ran_by' => php_sapi_name() . ' under ' . ($_SERVER['SERVER_SOFTWARE'] ?? '?')];
foreach (['memory_limit','upload_max_filesize','post_max_size','max_execution_time','date.timezone','log_errors','error_reporting','max_input_vars','open_basedir'] as $n) { $out[$n] = ini_get($n); }
echo json_encode($out, JSON_PRETTY_PRINT|JSON_UNESCAPED_SLASHES), "\n";
PHP
cat > $ROOT/.user.ini <<'INI'
memory_limit = 512M
max_input_vars = 4000
INI
echo 'PROOF_NOTE=anyone-could-read-this' > $ROOT/.env
chown -R www-data:www-data /var/www/vhosts/$D
chmod 750 /var/www/vhosts/$D
cat > $POOL <<'POOL'
; the domain's pool, in Plesk's folder, with Plesk's prefix and socket name
[example.test]
prefix = /var/www/vhosts/system/$pool
user = www-data
group = www-data

listen = php-fpm.sock
listen.owner = www-data
listen.group = www-data
listen.mode = 0660

chdir = /
pm = ondemand
pm.max_children = 2
pm.process_idle_timeout = 10s

php_value[memory_limit] = 256M
php_value[upload_max_filesize] = 64M
php_value[post_max_size] = 64M
php_admin_value[max_execution_time] = 120
php_value[date.timezone] = Asia/Karachi
php_admin_flag[log_errors] = on
php_value[error_reporting] = E_ALL & ~E_NOTICE
php_admin_value[open_basedir] = "/var/www/vhosts/example.test/:/tmp/"
POOL
cat > /etc/nginx/plesk.conf.d/vhosts/$D.conf <<'NGINX'
server {
	listen 127.0.0.1:8098;

	server_name example.test;
	server_name www.example.test;
	server_name ipv4.example.test;

	client_max_body_size 128m;

	proxy_read_timeout 600;

	root "/var/www/vhosts/example.test/httpdocs";
	access_log "/var/www/vhosts/system/example.test/logs/proxy_access_log";
	error_log "/var/www/vhosts/system/example.test/logs/proxy_error_log";

	location / {
		proxy_pass http://127.0.0.1:7080;
		proxy_set_header Host             $host;
		proxy_set_header X-Real-IP        $remote_addr;
		proxy_set_header X-Forwarded-For  $proxy_add_x_forwarded_for;
		proxy_set_header X-Accel-Internal /internal-nginx-static-location;
		access_log off;
	}

	location /internal-nginx-static-location/ {
		alias /var/www/vhosts/example.test/httpdocs/;
		add_header X-Powered-By PleskLin;
		internal;
	}

	index index.html index.cgi index.pl index.php index.xhtml index.htm index.shtml;

	include "/var/www/vhosts/system/example.test/conf/vhost_nginx.conf";
}
NGINX
echo 'include /etc/nginx/plesk.conf.d/vhosts/*.conf;' > $NGINX_PSA
cat > /etc/apache2/plesk.conf.d/vhosts/$D.conf <<'APACHE'
<VirtualHost 127.0.0.1:7080 >
	ServerName "example.test"
	ServerAlias "www.example.test"
	ServerAlias "ipv4.example.test"
	UseCanonicalName Off
	DocumentRoot "/var/www/vhosts/example.test/httpdocs"
	CustomLog /var/www/vhosts/system/example.test/logs/access_log combined
	ErrorLog "/var/www/vhosts/system/example.test/logs/error_log"
	<IfModule mod_suexec.c>
		SuexecUserGroup "www-data" "www-data"
	</IfModule>
	<IfModule mod_proxy_fcgi.c>
		<Files ~ (\.php$)>
			SetHandler proxy:unix:///var/www/vhosts/system/example.test/php-fpm.sock|fcgi://127.0.0.1:9000
		</Files>
	</IfModule>
</VirtualHost>
APACHE
printf 'Listen 127.0.0.1:7080\nIncludeOptional /etc/apache2/plesk.conf.d/vhosts/*.conf\n' > $APACHE_PSA
if [ $had_default = yes ]; then mv /etc/nginx/sites-enabled/default "$work/nginx-default"; fi
a2enmod -q proxy_fcgi >/dev/null
cat > "$work/fpm.conf" <<FPM
[global]
pid = $work/fpm.pid
error_log = $work/fpm.log
include = /opt/plesk/php/8.3/etc/php-fpm.d/*.conf
FPM
for f in $POOL /etc/nginx/plesk.conf.d/vhosts/$D.conf /etc/apache2/plesk.conf.d/vhosts/$D.conf; do
  say "  $f (line numbers as grep -n gives them):"
  grep -n . "$f" | sed 's/^/    /'
done
say "  $ROOT/.user.ini:"
sed 's/^/    /' $ROOT/.user.ini
php-fpm8.3 -y "$work/fpm.conf"
apache2ctl -k start 2>> "$work/apache-start.log"
nginx
sleep 1.5

say
say "## 2. What the old server answered (GET http://example.test/ through nginx, Apache and PHP-FPM)"
curl -s -D "$work/headers.txt" -H "Host: $D" http://127.0.0.1:8098/ > "$work/php-live.json"
sed -n '1p;/^Server:/p' "$work/headers.txt" | tr -d '\r' | sed 's/^/  /'
sed 's/^/  /' "$work/php-live.json"
check "$(live "$work/php-live.json" ran_by | cut -d/ -f1)" "fpm-fcgi under Apache" "PHP-FPM ran the script for Apache, behind nginx"
check "$(live "$work/php-live.json" memory_limit)" 512M "memory_limit is the .user.ini's 512M, over the pool's php_value 256M"
check "$(live "$work/php-live.json" max_input_vars)" 4000 "max_input_vars is the .user.ini's 4000"
check "$(live "$work/php-live.json" max_execution_time)" 120 "max_execution_time is the pool's php_admin_value 120"
check "$(live "$work/php-live.json" upload_max_filesize)" 64M "upload_max_filesize is the pool's 64M"
check "$(live "$work/php-live.json" error_reporting)" 32759 "error_reporting is the pool's E_ALL & ~E_NOTICE, 32759"
check "$(live "$work/php-live.json" log_errors)" 1 "log_errors is the pool's php_admin_flag on"
check "$(curl -s -o /dev/null -w '%{http_code}' -H "Host: $D" http://127.0.0.1:8098/.env)" 200 "the old server sent /.env to anyone who asked (Apache closes only .ht* by default); here it is closed (section 4)"

say
say "## 3. What Sifruno lists and plans, from those web servers and that pool"
say "# The broker's own code, as a test in its package (proof_test.go.txt). These SSH commands ran"
say "# on this machine, which plays the old server: nginx -T, apache2ctl -S, the reads of the"
say "# Apache files it names, the OpenLiteSpeed, PHP-FPM pool and version reads, stat, du and the"
say "# wp-config.php read (there is none, so no database sign-in runs). The crontab read is"
say "# answered empty, as cron is not installed here. The preflight's fetch is a real rsync with"
say "# serverHtaccessArgs' filter, read in place as Apache's."
cp $proof/proof_test.go.txt internal/hostaccounts/zz_proof_linux_test.go
mkdir -p "$work/stage"
(umask 022; PROOF_STAGE="$work/stage" PROOF_OUT="$work/carried.json" \
  go test ./internal/hostaccounts -run TestProofPanelServer -count=1 -v 2>&1) |
  grep -v '^sifruno broker' | sed "s|$work/stage|\$STAGE|g; s/^/  /"
python3 -I - "$work/carried.json" "$work/php-live.json" <<'PY'
import json, sys
carried = json.load(open(sys.argv[1])); live = json.load(open(sys.argv[2]))
def same(c, p):
    if c.lower() in ('off', '0', ''): return p in ('', '0')
    if c.lower() in ('on', '1'): return p == '1'
    return c == p
for k, v in sorted(carried.items()):
    if k in live:
        print(("PASS" if same(v, live[k]) else "FAIL") + f"  {k}: the copy carries {v!r}; the old server applied {live[k]!r}")
for k in sorted(set(live) - set(carried) - {'ran_by'}):
    print(f"      {k}: not carried; the old server applied {live[k]!r}")
PY
nginx -s quit 2>/dev/null
apache2ctl -k stop 2>> "$work/apache-start.log"
kill -QUIT "$(cat "$work/fpm.pid")"

say
say "## 4. HestiaCP's hidden-file location on a real nginx, beside the rule every website gets here"
say "# HestiaCP's nginx closes hidden names with: location ~ /\\.(?!well-known\\/|file) { deny all; return 404; }"
say "# (its template, as internal/sitesource/front_test.go holds it). Every file below exists, so"
say "# nginx's 404 is that location. Sifruno's answer is olsweb's denyRules as Go's regexp reads"
say "# them (the unit test's reading; OpenLiteSpeed itself is not run here)."
H=/var/www/sifruno-hestia-proof
mkdir -p $H/www/.git $H/www/a $H/www/.well-known/acme-challenge
for f in index.html .env .git/config .htaccess .user.ini a/.npmrc .file .filezilla .well-known/security.txt .well-known/acme-challenge/tok .well-known/.hidden; do echo x > "$H/www/$f"; done
cat > $H/nginx.conf <<HN
pid $work/hestia-nginx.pid;
error_log $work/hestia-error.log;
events {}
http {
    access_log off;
    server {
        listen 127.0.0.1:8099;
        root $H/www;
        location ~ /\.(?!well-known\/|file) {
            deny all;
            return 404;
        }
        location / { }
    }
}
HN
nginx -c $H/nginx.conf
sleep 0.5
paths="/index.html /.env /.git/config /.htaccess /.user.ini /a/.npmrc /.file /.filezilla /.well-known/security.txt /.well-known/acme-challenge/tok /.well-known/.hidden"
printf '%s\n' $paths > "$work/paths.txt"
cp $proof/deny_test.go.txt internal/olsweb/zz_proof_test.go
(umask 022; PROOF_PATHS="$work/paths.txt" PROOF_DENIED="$work/denied.txt" go test ./internal/olsweb -run TestProofDenyRules -count=1 > "$work/deny-test.txt" 2>&1) || { cat "$work/deny-test.txt"; exit 1; }
for p in $paths; do
  code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:8099$p")
  case $code in 404) nginx_says=closed;; 200) nginx_says=served;; *) nginx_says="answered $code";; esac
  if grep -qxF "$p" "$work/denied.txt"; then here=closed; else here=served; fi
  case $nginx_says/$here in closed/closed|served/served) verdict=PASS;; served/closed) verdict=MORE;; *) verdict=FAIL;; esac
  printf '%-5s %-32s HestiaCP nginx: %-7s Sifruno: %s\n' $verdict "$p" "$nginx_says" $here
done
say "# PASS: the same answer. MORE: open on HestiaCP, closed here (every hidden name except"
say "# /.well-known/ is closed for every website). FAIL: any other pair, such as a name HestiaCP"
say "# closed that is open here."
