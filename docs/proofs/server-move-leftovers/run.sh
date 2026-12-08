#!/usr/bin/env bash
# Proof: two PHP behaviours of a move from another Linux server, on real
# web servers.
#   1. A fastcgi_param PHP_VALUE in nginx's http block reaches exactly the
#      PHP locations nginx 1.24 hands it to, and Sifruno carries it for
#      those websites and for no other.
#   2. The php_admin lines Sifruno now writes for a setting the old server
#      locked keep the website's own ini_set from changing it on a real
#      OpenLiteSpeed with LSPHP 8.3; the php_value lines it wrote before did
#      not.
# Run as root in a throwaway Ubuntu 24.04 container or VM with nginx 1.24,
# PHP-FPM 8.3 (php8.3-fpm), OpenLiteSpeed 1.9.5 and lsphp83 (installed as
# docs/proofs/server-openlitespeed/run.sh says), curl, python3 and Go,
# with nginx, PHP-FPM, OpenLiteSpeed and Apache stopped, from the
# repository root:
#   bash docs/proofs/server-move-leftovers/run.sh /path/to/empty/work/dir
# It runs nginx and PHP-FPM from configuration in the work folder on
# 127.0.0.1:8197 and 127.0.0.1:9197, with the websites' files in
# /srv/sifruno-proof-leftovers; changes OpenLiteSpeed's server
# configuration as CyberPanel does and puts the package's back at the end;
# writes two sites below /home and their users (lockd1234, unlck1234), and
# removes them; and copies two test files into the repository for the run.
set -euo pipefail
work=$(realpath -m "${1:?a work folder}")
proof=$PWD/docs/proofs/server-move-leftovers
WWW=/srv/sifruno-proof-leftovers
LSWS=/usr/local/lsws
CONF=$LSWS/conf/httpd_config.conf
SITES="locked.example.test:lockd1234 unlocked.example.test:unlck1234"
for b in /usr/sbin/nginx /usr/sbin/php-fpm8.3 $LSWS/bin/openlitespeed $LSWS/lsphp83/bin/lsphp; do
  [ -x $b ] || { echo "$b is not installed" >&2; exit 1; }
done
if pgrep -x 'nginx|php-fpm8.3|openlitespeed|lshttpd|litespeed|apache2' >/dev/null; then echo "a web server or PHP-FPM is running already" >&2; exit 1; fi
[ ! -e $WWW ] || { echo "$WWW is there already" >&2; exit 1; }
for s in $SITES; do
  d=${s%%:*} u=${s##*:}
  if [ -e /home/$d ] || [ -e $LSWS/conf/vhosts/$d ] || id "$u" >/dev/null 2>&1; then echo "/home/$d, its vhost or user $u is there already" >&2; exit 1; fi
done
mkdir -p "$work"
NG=$work/nginx FPM=$work/fpm
cp -p $CONF "$work/httpd_config.conf.package"
cleanup() {
  set +e
  rm -f internal/sitesource/zz_proof_test.go internal/olsweb/zz_proof_test.go
  [ -f $NG/nginx.pid ] && nginx -p $NG/ -c $NG/conf/nginx.conf -s quit 2>/dev/null
  [ -f $FPM/php-fpm.pid ] && kill -QUIT "$(cat $FPM/php-fpm.pid)" 2>/dev/null
  $LSWS/bin/lswsctrl stop >/dev/null 2>&1
  sleep 2
  cp -p "$work/httpd_config.conf.package" $CONF
  rm -rf $WWW
  for s in $SITES; do
    d=${s%%:*} u=${s##*:}
    rm -rf /home/$d $LSWS/conf/vhosts/$d
    # LSPHP's processes outlive the server's stop; userdel refuses a user
    # with processes.
    pkill -u "$u" 2>/dev/null && sleep 1
    userdel "$u" >/dev/null 2>&1
  done
}
trap cleanup EXIT

say() { printf '%s\n' "$*"; }
check() { if [ "$1" = "$2" ]; then say "PASS  $3"; else say "FAIL  $3 (got $1, want $2)"; fi; }

say "## 1. nginx's http-level PHP_VALUE, on nginx and PHP-FPM"
say "# nginx hands a location the fastcgi_param lines of the nearest level that sets any, and"
say "# none of an outer level once a nearer one sets one (ngx_http_fastcgi_merge_loc_conf)."
say "# Six websites share one http block that sets PHP_VALUE twice around their include."
nginx -v 2>&1 | sed 's/^/  /'
php-fpm8.3 -v | sed -n 1p | sed 's/^/  /'
mkdir -p $NG/conf/sites $NG/logs $NG/tmp $FPM $WWW/www
cp /etc/nginx/fastcgi.conf $NG/conf/fastcgi.conf
printf '%s\n' '<?php echo ini_get("memory_limit"), "\n";' > $WWW/www/index.php
chmod 755 $WWW $WWW/www && chmod 644 $WWW/www/index.php
cat > $NG/conf/nginx.conf <<'CONF'
user nobody nogroup;
worker_processes 1;
pid @NG@/nginx.pid;
error_log @NG@/logs/error.log;
events { worker_connections 64; }
http {
    access_log off;
    client_body_temp_path @NG@/tmp/body;
    fastcgi_temp_path @NG@/tmp/fastcgi;
    proxy_temp_path @NG@/tmp/proxy;
    uwsgi_temp_path @NG@/tmp/uwsgi;
    scgi_temp_path @NG@/tmp/scgi;
    include fastcgi.conf;
    fastcgi_param PHP_VALUE "memory_limit=111M";
    include @NG@/conf/sites/*.conf;
    fastcgi_param PHP_VALUE "memory_limit=123M";
}
CONF
site() { # name server-lines location-lines
  cat <<SITE
server {
    listen 127.0.0.1:8197;
    server_name $1.example.test;
    root $WWW/www;
$2
    location ~ \.php\$ {
        fastcgi_pass 127.0.0.1:9197;
$3
    }
}
SITE
}
site a "" "" > $NG/conf/sites/a.conf
site b "" "        include fastcgi.conf;" > $NG/conf/sites/b.conf
site c "    include fastcgi.conf;" "" > $NG/conf/sites/c.conf
site d "    include fastcgi.conf;
    fastcgi_param PHP_VALUE \"memory_limit=77M\";" "" > $NG/conf/sites/d.conf
site e "    fastcgi_param SCRIPT_FILENAME \$document_root\$fastcgi_script_name;
    fastcgi_param REQUEST_METHOD \$request_method;" "" > $NG/conf/sites/e.conf
site f "" "        include fastcgi.conf;
        fastcgi_param PHP_VALUE \"memory_limit=99M\";" > $NG/conf/sites/f.conf
sed -i "s|@NG@|$NG|g" $NG/conf/nginx.conf
cat > $FPM/php-fpm.conf <<CONF
[global]
pid = $FPM/php-fpm.pid
error_log = $FPM/error.log
[proof]
user = nobody
group = nogroup
listen = 127.0.0.1:9197
pm = static
pm.max_children = 2
; A fresh worker for each request: a worker keeps the PHP_VALUE a
; request set for the requests after it (seen in this proof's first run,
; where a site that sent none answered the 123M another had just set).
pm.max_requests = 1
CONF
php-fpm8.3 -y $FPM/php-fpm.conf
nginx -p $NG/ -c $NG/conf/nginx.conf
sleep 1
default=$(sed -n 's/^memory_limit *= *//p' /etc/php/8.3/fpm/php.ini)
say "  PHP-FPM's own memory_limit (/etc/php/8.3/fpm/php.ini): $default"
nginx -T -p $NG/ -c $NG/conf/nginx.conf 2>/dev/null > "$work/nginx-T.txt"
say "  nginx -T's answer, without fastcgi.conf's own lines and the temp paths:"
awk '/^# configuration file /{skip = /fastcgi\.conf:$/; print; next} !skip && !/_temp_path/' "$work/nginx-T.txt" |
  sed "s|$work|\$WORK|g; s/^/    /; s/ *$//" | grep -v '^ *$'
say
say "  What PHP-FPM applied (GET /index.php, which prints memory_limit) beside what Sifruno"
say "  carries, read from that nginx -T answer by the broker's own code (nginx_test.go.txt):"
cp $proof/nginx_test.go.txt internal/sitesource/zz_proof_test.go
(umask 022; PROOF_DUMP="$work/nginx-T.txt" go test ./internal/sitesource -run TestProofNginxHTTPPHPValue -count=1 -v 2>&1) |
  grep -E '^(SITE|NOTE|REFUSED) ' | sed "s|$work|\$WORK|g" > "$work/sifruno.txt"
for s in a b c d e f; do
  live=$(curl -s -H "Host: $s.example.test" http://127.0.0.1:8197/index.php)
  carried=$(sed -n "s/^SITE $s.example.test carries memory_limit=\([^ ]*\) .*/\1/p" "$work/sifruno.txt")
  if [ -n "$carried" ]; then want=$carried what="the carried memory_limit $carried"; else want=$default what="PHP's own memory_limit $default (nothing carried)"; fi
  say "  $s.example.test: PHP-FPM applied memory_limit $live"
  grep -E "^(SITE|NOTE|REFUSED) $s\.example\.test " "$work/sifruno.txt" | cut -d' ' -f3- | sed 's/^/      Sifruno: /; s/ *$//'
  check "$live" "$want" "$s.example.test: the copy gets $what, as PHP-FPM applied"
done
nginx -p $NG/ -c $NG/conf/nginx.conf -s quit 2>/dev/null
kill -QUIT "$(cat $FPM/php-fpm.pid)"
rm -f internal/sitesource/zz_proof_test.go

say
say "## 2. A locked PHP setting stays locked on the copy, on OpenLiteSpeed and LSPHP"
say "# olsweb's Render writes each website's vhost.conf. Its phpIniOverride block for one website's"
say "# settings, as written now (php_admin for the two the old server locked) and as written"
say "# before (php_value and php_flag for all four), rendered by phpadmin_test.go.txt:"
$LSWS/bin/openlitespeed -v 2>&1 | sed -n 1p | sed 's/^/  /; s/ *$//'
$LSWS/lsphp83/bin/lsphp -v | sed -n 1p | sed 's/^/  /'
mkdir -p "$work/blocks"
cp $proof/phpadmin_test.go.txt internal/olsweb/zz_proof_test.go
(umask 022; PROOF_OUT="$work/blocks" go test ./internal/olsweb -run TestProofPHPAdminBlock -count=1 > "$work/blocks.log" 2>&1) || { cat "$work/blocks.log"; exit 1; }
rm -f internal/olsweb/zz_proof_test.go
for b in locked unlocked; do say "  $b:"; sed 's/^/    /' "$work/blocks/$b.txt"; done
cat > "$work/index.php" <<'PHP'
<?php
header('Content-Type: application/json');
$out = [];
foreach (['max_execution_time' => '5', 'display_errors' => '1', 'memory_limit' => '64M', 'html_errors' => '0'] as $n => $v) {
    $before = ini_get($n);
    $took = ini_set($n, $v) !== false;
    $out[$n] = ['before' => $before, 'ini_set' => $took ? 'took' : 'refused', 'after' => ini_get($n)];
}
echo json_encode($out, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES), "\n";
PHP
say "# Each website's index.php asks PHP to change all four with ini_set:"
sed 's/^/    /' "$work/index.php"
for s in $SITES; do
  d=${s%%:*} u=${s##*:}
  useradd -M -d /home/$d -s /usr/sbin/nologin "$u"
  mkdir -p /home/$d/public_html /home/$d/logs $LSWS/conf/vhosts/$d
  cp "$work/index.php" /home/$d/public_html/index.php
  chown "$u:$u" /home/$d /home/$d/logs && chmod 711 /home/$d
  chown -R "$u:nogroup" /home/$d/public_html && chmod 750 /home/$d/public_html
  block=$work/blocks/${d%%.*}.txt
  cat > $LSWS/conf/vhosts/$d/vhost.conf <<VH
docRoot                   \$VH_ROOT/public_html
vhDomain                  \$VH_NAME

index  {
  useServer               0
  indexFiles              index.php
}

scripthandler  {
  add                     lsapi:$u php
}

extprocessor $u {
  type                    lsapi
  address                 UDS://tmp/lshttpd/$u.sock
  maxConns                2
  env                     LSAPI_CHILDREN=2
  initTimeout             60
  retryTimeout            0
  autoStart               1
  path                    $LSWS/lsphp83/bin/lsphp
  extUser                 $u
  extGroup                $u
}

phpIniOverride  {
$(cat "$block")
}
VH
done
python3 -I - "$CONF" $SITES <<'PY'
import sys, re
path, sites = sys.argv[1], [s.split(':')[0] for s in sys.argv[2:]]
s = open(path).read()
s, n = re.subn(r'(listener Default\{\n\s*address\s+)\*:8088', r'\1*:80', s)
assert n == 1
maps = ''.join(f'  map                     {d} {d}\n' for d in sites)
s, n = re.subn(r'(listener Default\{\n(?:.*\n)*?\s*map\s+Example \*\n)', lambda m: m.group(1) + maps, s, count=1)
assert n == 1
for d in sites:
    s += f'''
virtualHost {d} {{
  vhRoot                  /home/$VH_NAME
  configFile              $SERVER_ROOT/conf/vhosts/$VH_NAME/vhost.conf
  allowSymbolLink         1
  enableScript            1
  restrained              1
}}
'''
open(path, 'w').write(s)
PY
$LSWS/bin/lswsctrl start >/dev/null
sleep 3
pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null || { tail -20 $LSWS/logs/error.log; exit 1; }
field() { python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]][sys.argv[3]])' "$@"; }
for s in $SITES; do
  d=${s%%:*}
  curl -s -H "Host: $d" http://127.0.0.1/index.php > "$work/$d.json"
  say "  GET http://$d/index.php:"
  sed 's/^/    /' "$work/$d.json"
done
L=$work/locked.example.test.json U=$work/unlocked.example.test.json
check "$(field $L max_execution_time ini_set)/$(field $L max_execution_time after)" refused/120 "locked: php_admin_value max_execution_time 120 refused the website's ini_set and stayed 120"
check "$(field $L display_errors ini_set)/$(field $L display_errors after)" refused/0 "locked: php_admin_flag display_errors off refused the website's ini_set and stayed off"
check "$(field $L memory_limit before)/$(field $L memory_limit ini_set)/$(field $L memory_limit after)" 256M/took/64M "locked: memory_limit, not locked on the old server, is 256M and the website's ini_set changed it"
check "$(field $L html_errors before)/$(field $L html_errors ini_set)/$(field $L html_errors after)" 1/took/0 "locked: html_errors, not locked on the old server, is on and the website's ini_set changed it"
check "$(field $U max_execution_time before)/$(field $U max_execution_time ini_set)/$(field $U max_execution_time after)" 120/took/5 "unlocked (as written before): php_value max_execution_time 120 let the website's ini_set make it 5"
check "$(field $U display_errors before)/$(field $U display_errors ini_set)/$(field $U display_errors after)" 0/took/1 "unlocked (as written before): php_flag display_errors off let the website's ini_set turn it on"
