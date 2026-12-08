#!/usr/bin/env bash
# Proof: the PHP settings a move from another Linux server carries from the
# website's PHP-FPM pool are the ones PHP-FPM applied there, under nginx's
# PHP_VALUE and the website's .user.ini. Run as root in a throwaway Ubuntu
# 24.04 container or VM with nginx, php8.3-fpm, rsync, curl, python3 and Go
# installed, from the repository root:
#   bash docs/proofs/server-fpm-pool-settings/run.sh /path/to/empty/work/dir
# It rewrites /var/www/blog and /var/www/fpmproof, writes pool files named
# sifruno-*.conf into /etc/php/8.3/fpm/pool.d (the folder Sifruno reads a
# Debian or Ubuntu server's pools from) and removes them at the end, starts
# its own nginx and PHP-FPM on 127.0.0.1:8096 and :8097, copies
# proof_test.go.txt into internal/hostaccounts for the run and removes it,
# and stops its servers at the end.
set -euo pipefail
work=${1:?a work folder}
proof=$PWD/docs/proofs/server-fpm-pool-settings
P=/var/www/fpmproof
POOL=/etc/php/8.3/fpm/pool.d/sifruno-proof.conf
mkdir -p "$work"
cleanup() {
  rm -f internal/hostaccounts/zz_proof_linux_test.go /etc/php/8.3/fpm/pool.d/sifruno-proof.conf /etc/php/8.3/fpm/pool.d/sifruno-case-*.conf
  for pid in $P/nginx.pid $P/fpm.pid $P/cases-nginx.pid $P/cases.pid; do
    if [ -f "$pid" ]; then kill -QUIT "$(cat "$pid")" 2>/dev/null || true; fi
  done
}
trap cleanup EXIT

say() { printf '%s\n' "$*"; }
check() { if [ "$1" = "$2" ]; then say "PASS  $3"; else say "FAIL  $3 (got $1, want $2)"; fi; }

say "## 1. The old server: nginx and PHP-FPM, with the website's own pool"
nginx -v 2>&1 | sed 's/^/  /'
php-fpm8.3 -v | sed -n 1p | sed 's/^/  /'
mkdir -p $P/conf.d /var/www/blog /run/php
rm -f /var/www/blog/.user.ini /var/www/blog/index.php /var/www/blog/waf.php
rm -rf /var/www/blog/sub /var/www/blog/old
cat > /var/www/blog/index.php <<'EOF'
<?php
header('Content-Type: application/json');
$names = ['memory_limit','max_execution_time','upload_max_filesize','max_input_vars','post_max_size','error_reporting','display_errors','date.timezone','max_input_time','log_errors','session.gc_maxlifetime','open_basedir','error_log','session.save_path','auto_prepend_file'];
$out = [];
foreach ($names as $n) { $out[$n] = ini_get($n); }
$out['waf_ran'] = defined('PROOF_WAF_RAN');
echo json_encode($out, JSON_PRETTY_PRINT|JSON_UNESCAPED_SLASHES), "\n";
EOF
echo '<?php define("PROOF_WAF_RAN", true);' > /var/www/blog/waf.php
cat > /var/www/blog/.user.ini <<'EOF'
; the website's own settings
memory_limit = 512M
max_execution_time = 300
max_input_vars = 4000
session.gc_maxlifetime = 7200
EOF
chown -R www-data:www-data /var/www/blog
cat > $POOL <<'EOF'
; The website's own pool, as a control panel writes one
[blog]
user = www-data
group = www-data
listen = /run/php/sifruno-blog.sock
listen.owner = www-data
listen.group = www-data
pm = static
pm.max_children = 1
php_value[memory_limit] = 128M
php_value[memory_limit] = 256M
php_admin_value[max_execution_time] = 90
php_value[upload_max_filesize] = 16M
php_admin_value[upload_max_filesize] = 32M
php_flag[display_errors] = off
php_value[post_max_size] = "40M" ; quoted, with a comment
php_value[error_reporting] = E_ALL & ~E_NOTICE
php_value[date.timezone] = Asia/Karachi
php_value[ max_input_time ] = 120
php_admin_value[open_basedir] = /var/www/blog:/tmp
php_admin_value[error_log] = /var/www/fpmproof/blog-error.log
php_value[session.save_path] = /var/www/fpmproof/sessions
php_admin_flag[log_errors] = on
php_admin_value[auto_prepend_file] = /var/www/blog/waf.php
EOF
cat > $P/fpm.conf <<EOF
[global]
pid = $P/fpm.pid
error_log = $P/fpm.log
include = $POOL
EOF
cat > $P/nginx.conf <<'EOF'
user www-data;
pid /var/www/fpmproof/nginx.pid;
error_log /var/www/fpmproof/nginx-error.log;
events {}
http {
    access_log off;
    include /var/www/fpmproof/conf.d/*.conf;
}
EOF
cat > $P/conf.d/blog.conf <<'EOF'
server {
    listen 127.0.0.1:8096;
    server_name blog.example.test;
    root /var/www/blog;
    index index.php;
    location / { try_files $uri $uri/ /index.php?$args; }
    location ~ \.php$ {
        include /etc/nginx/fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_param PHP_VALUE "upload_max_filesize=64M \n max_input_vars=3000";
        fastcgi_pass unix:/run/php/sifruno-blog.sock;
    }
}
EOF
say "  the website's pool, $POOL (line numbers as grep -n gives them):"
grep -n . $POOL | sed 's/^/    /'
say "  the website's block, as nginx -T prints it:"
sed 's/^/    /' $P/conf.d/blog.conf
say "  its document root's .user.ini:"
sed 's/^/    /' /var/www/blog/.user.ini
php-fpm8.3 -y $P/fpm.conf
nginx -c $P/nginx.conf
nginx -T -c $P/nginx.conf > "$work/nginx-T.txt" 2>/dev/null
sleep 1.5

say
say "## 2. What PHP-FPM applied on the old server (GET http://blog.example.test/ through its nginx)"
curl -s -H 'Host: blog.example.test' http://127.0.0.1:8096/index.php > "$work/php-live.json"
sed 's/^/  /' "$work/php-live.json"
live() { python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$1" "$2"; }
default_input_time=$(php-fpm8.3 -i 2>/dev/null | sed -n 's/^max_input_time => \([^ ]*\) => .*/\1/p')
check "$(live "$work/php-live.json" memory_limit)" 512M "memory_limit is the .user.ini's 512M, over the pool's php_value (128M, its first line; the 256M after it does nothing)"
check "$(live "$work/php-live.json" max_execution_time)" 90 "max_execution_time is the pool's php_admin_value 90: the .user.ini's 300 does nothing"
check "$(live "$work/php-live.json" upload_max_filesize)" 64M "upload_max_filesize is PHP_VALUE's 64M, over the pool's php_admin_value 32M (which beat its php_value 16M)"
check "$(live "$work/php-live.json" max_input_vars)" 4000 "max_input_vars is the .user.ini's 4000, over PHP_VALUE's 3000"
check "$(live "$work/php-live.json" post_max_size)" 40M "post_max_size is the pool's quoted \"40M\""
check "$(live "$work/php-live.json" error_reporting)" 32759 "error_reporting is the pool's E_ALL & ~E_NOTICE, 32759"
check "$(live "$work/php-live.json" display_errors)" 0 "display_errors is the pool's php_flag off, which PHP-FPM stores as 0"
check "$(live "$work/php-live.json" log_errors)" 1 "log_errors is the pool's php_admin_flag on"
check "$(live "$work/php-live.json" max_input_time)" "$default_input_time" "max_input_time is php.ini's $default_input_time: the pool's line with spaces in the brackets set nothing"
check "$(live "$work/php-live.json" waf_ran)" True "the pool's auto_prepend_file ran before the script"

say
say "## 3. The plan Sifruno makes of the move, from that nginx -T, that pool and that folder"
say "# The broker's own code, as a test in its package (proof_test.go.txt): the website from nginx -T"
say "# (sitesource), its pool from the real FPMPoolsCommand and FPMVersionsCommand (ResolvePHP), the"
say "# preflight's fetch by rsync with serverHtaccessArgs' own filter, ServerPreflight's nginx steps, the"
say "# scan, and planMigration. The plan's other SSH answers (stat, wp-config.php, du, crontab, the"
say "# database sign-in) are the unit tests' fixture's."
cp $proof/proof_test.go.txt internal/hostaccounts/zz_proof_linux_test.go
mkdir -p "$work/stage"
(umask 022; PROOF_DUMP="$work/nginx-T.txt" PROOF_STAGE="$work/stage" PROOF_OUT="$work/carried.json" \
  go test ./internal/hostaccounts -run TestProofServerPoolSettings -count=1 -v 2>&1) |
  grep -v '^sifruno broker' | sed "s|$work/stage|\$STAGE|g; s/^/  /"
python3 -I - "$work/carried.json" "$work/php-live.json" <<'EOF'
import json, sys
carried = json.load(open(sys.argv[1])); live = json.load(open(sys.argv[2]))
def same(c, p):
    if c.lower() in ('off', '0', ''): return p in ('', '0')
    if c.lower() in ('on', '1'): return p == '1'
    return c == p
for k, v in sorted(carried.items()):
    print(("PASS" if same(v, live.get(k)) else "FAIL") + f"  {k}: the copy carries {v!r}; PHP-FPM applied {live.get(k)!r}")
for k in sorted(set(live) - set(carried)):
    print(f"      {k}: not carried; PHP-FPM applied {live[k]!r}")
EOF
kill -QUIT "$(cat $P/nginx.pid)" "$(cat $P/fpm.pid)"
rm -f $P/nginx.pid $P/fpm.pid "$POOL"

say
say "## 4. Sifruno's pool reader beside PHP-FPM's, one pool at a time"
say "# Each case is written as its own pool, cNN, in /etc/php/8.3/fpm/pool.d/sifruno-case-NN.conf."
say "# Sifruno's reading is the real FPMPoolsCommand over those files, ParseFPMPools and"
say "# FPMPoolSettings. PHP-FPM's is php-fpm -t on the case alone, then ini_get through nginx from a"
say "# PHP-FPM running every case that starts, beside a pool with no PHP lines for the defaults"
say "# (SIFRUNO_PROOF_VARS=2500 in its environment). PASS: the same value, or neither applies it."
say "# REFUSED: PHP-FPM applied it and the copy refuses it, with the reason the plan gives. OWN: a"
say "# folder or handler of the old server's own, which the plan names in one note. NEWER: a php_flag"
say "# value PHP-FPM 8.3.6 refuses to start with and PHP-FPM 8.2.19, 8.3.7 and later take, which the"
say "# copy reads as they do (from php-src's fpm_conf_set_boolean at those tags; not run here)."
python3 -I $proof/pool_read.py $proof/corpus.json write
(umask 022; PROOF_CORPUS=$proof/corpus.json PROOF_READ="$work/sifruno-read.json" \
  go test ./internal/hostaccounts -run TestProofPoolLines -count=1 > "$work/reader-test.txt" 2>&1) || { cat "$work/reader-test.txt"; exit 1; }
python3 -I $proof/pool_read.py $proof/corpus.json read "$work/php-read.json"
python3 -I $proof/compare.py $proof/corpus.json "$work/sifruno-read.json" "$work/php-read.json" | sed 's/^/  /'
