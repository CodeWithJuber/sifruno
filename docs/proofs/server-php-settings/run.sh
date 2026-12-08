#!/usr/bin/env bash
# Proof: the PHP settings a move from another Linux server carries are the
# ones nginx and PHP-FPM applied there. Run as root in a throwaway Ubuntu
# 24.04 container or VM with nginx, php8.3-fpm, rsync, curl, python3 and
# Go installed, from the repository root:
#   bash docs/proofs/server-php-settings/run.sh /path/to/empty/work/dir
# It writes /var/www/blog, /var/www/difftest and /var/www/phpproof, starts
# its own nginx and PHP-FPM on 127.0.0.1:8089 and :8090, copies
# proof_test.go.txt into internal/hostaccounts for the run and removes it,
# and stops both servers at the end.
set -euo pipefail
work=${1:?a work folder}
proof=$PWD/docs/proofs/server-php-settings
P=/var/www/phpproof
mkdir -p "$work"

say() { printf '%s\n' "$*"; }
check() { if [ "$1" = "$2" ]; then say "PASS  $3"; else say "FAIL  $3 (got $1, want $2)"; fi; }

say "## 1. The old server: nginx and PHP-FPM"
nginx -v 2>&1 | sed 's/^/  /'
php-fpm8.3 -v | sed -n 1p | sed 's/^/  /'
rsync --version | sed -n 1p | sed 's/^/  /'
mkdir -p $P/conf.d /var/www/blog/old /var/www/blog/sub /var/www/difftest /run/php
cat > /var/www/blog/index.php <<'EOF'
<?php
header('Content-Type: application/json');
$names = ['memory_limit','upload_max_filesize','post_max_size','max_input_vars','error_reporting','display_errors','max_execution_time','date.timezone','open_basedir','session.gc_maxlifetime','auto_prepend_file'];
$out = [];
foreach ($names as $n) { $out[$n] = ini_get($n); }
$out['waf_ran'] = defined('PROOF_WAF_RAN');
echo json_encode($out, JSON_PRETTY_PRINT|JSON_UNESCAPED_SLASHES), "\n";
EOF
cp /var/www/blog/index.php /var/www/blog/sub/index.php
echo '<?php define("PROOF_WAF_RAN", true);' > /var/www/blog/waf.php
printf 'Require all denied\n' > /var/www/blog/old/.htaccess
printf 'memory_limit = 64M\n' > /var/www/blog/sub/.user.ini
cat > /var/www/blog/.user.ini <<'EOF'
; settings the old host's control panel wrote
memory_limit = 512M
upload_max_filesize = "128M"   ; quoted, with a comment
error_reporting = E_ALL & ~E_DEPRECATED & ~E_STRICT
display_errors = Off
max_execution_time = 120
date.timezone = Asia/Karachi
# a hash line, which PHP 7 and later skip
open_basedir = /var/www/blog
session.gc_maxlifetime = 7200
EOF
cat > /var/www/difftest/index.php <<'EOF'
<?php
header('Content-Type: application/json');
$n = $_GET['n'] ?? '';
echo json_encode(['name' => $n, 'value' => ini_get($n)], JSON_UNESCAPED_SLASHES), "\n";
EOF
rm -f /var/www/difftest/.user.ini
chown -R www-data:www-data /var/www/blog /var/www/difftest
cat > $P/fpm.conf <<'EOF'
[global]
pid = /var/www/phpproof/fpm.pid
error_log = /var/www/phpproof/fpm.log
[proof]
user = www-data
group = www-data
listen = /run/php/proof.sock
listen.owner = www-data
listen.group = www-data
pm = static
pm.max_children = 2
php_admin_value[user_ini.cache_ttl] = 0
EOF
cat > $P/nginx.conf <<'EOF'
user www-data;
pid /var/www/phpproof/nginx.pid;
error_log /var/www/phpproof/nginx-error.log;
events {}
http {
    access_log off;
    include /var/www/phpproof/conf.d/*.conf;
}
EOF
cat > $P/conf.d/blog.conf <<'EOF'
server {
    listen 127.0.0.1:8089;
    server_name blog.example.test;
    root /var/www/blog;
    index index.php;
    location / { try_files $uri $uri/ /index.php?$args; }
    location ~ \.php$ {
        include /etc/nginx/fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_param PHP_VALUE "memory_limit=256M \n upload_max_filesize=64M \n post_max_size=64M \n max_input_vars=2000 \n auto_prepend_file=/var/www/blog/waf.php";
        fastcgi_pass unix:/run/php/proof.sock;
    }
}
server {
    listen 127.0.0.1:8090;
    server_name diff.example.test;
    root /var/www/difftest;
    location ~ \.php$ {
        include /etc/nginx/fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_pass unix:/run/php/proof.sock;
    }
}
EOF
say "  the website's block, as nginx -T prints it:"
sed 's/^/    /' $P/conf.d/blog.conf | sed -n 1,13p
say "  its document root's .user.ini (cat -A shows the line ends):"
cat -A /var/www/blog/.user.ini | sed 's/^/    /'
say "  and /var/www/blog/sub/.user.ini: memory_limit = 64M"
php-fpm8.3 -y $P/fpm.conf -D
nginx -c $P/nginx.conf
nginx -T -c $P/nginx.conf > "$work/nginx-T.txt" 2>/dev/null
sleep 1.5

say
say "## 2. What PHP-FPM applied on the old server (GET http://blog.example.test/ through its nginx)"
curl -s -H 'Host: blog.example.test' http://127.0.0.1:8089/index.php > "$work/php-live.json"
sed 's/^/  /' "$work/php-live.json"
sleep 1.2
curl -s -H 'Host: blog.example.test' http://127.0.0.1:8089/sub/index.php > "$work/php-live-sub.json"
live() { python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$1" "$2"; }
check "$(live "$work/php-live.json" memory_limit)" 512M "memory_limit is the .user.ini's 512M, not PHP_VALUE's 256M: .user.ini comes later"
check "$(live "$work/php-live.json" upload_max_filesize)" 128M "upload_max_filesize is the .user.ini's 128M, not PHP_VALUE's 64M"
check "$(live "$work/php-live.json" post_max_size)" 64M "post_max_size is PHP_VALUE's 64M, which the .user.ini does not set"
check "$(live "$work/php-live.json" waf_ran)" True "PHP_VALUE's auto_prepend_file ran before the script"
check "$(live "$work/php-live-sub.json" memory_limit)" 64M "below /sub/, its own .user.ini's 64M applies (a folder's .user.ini, not carried)"

say
say "## 3. The plan Sifruno makes of the move, from that nginx -T and that folder"
say "# The broker's own code, as a test in its package (proof_test.go.txt): the website from nginx -T"
say "# (sitesource), the preflight's fetch by rsync with serverHtaccessArgs' own filter (the remote shell,"
say "# sender and host taken off), ServerPreflight's nginx steps (writeConverted, keepUserINI), the scan,"
say "# and planMigration. The plan's other SSH answers (stat, wp-config.php, du, crontab, the database"
say "# sign-in) are the unit tests' fixture's; the PHP-FPM pool and version commands run here."
cp $proof/proof_test.go.txt internal/hostaccounts/zz_proof_linux_test.go
trap 'rm -f internal/hostaccounts/zz_proof_linux_test.go' EXIT
mkdir -p "$work/stage"
(umask 022; PROOF_DUMP="$work/nginx-T.txt" PROOF_STAGE="$work/stage" PROOF_OUT="$work/carried.json" \
  go test ./internal/hostaccounts -run TestProofServerPHPSettings -count=1 -v 2>&1) |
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

say
say "## 4. Sifruno's .user.ini reader beside PHP-FPM's, one .user.ini at a time"
say "# Each case is written alone as /var/www/difftest/.user.ini (a site with no PHP_VALUE); PHP-FPM's"
say "# value is ini_get through nginx, 1.2 s after the write (PHP-FPM keeps a .user.ini for the rest of"
say "# the second it read it, whatever user_ini.cache_ttl says), and its default is the same read with"
say "# no .user.ini. Sifruno's is htaccess.UserINISettings. PASS: the same value, or neither applies it."
say "# REFUSED: PHP applied it and the copy refuses it, with the reason the plan gives. NOTE: PHP-FPM"
say "# failed the request, so no working site has the line."
(umask 022; PROOF_CORPUS=$proof/corpus.json PROOF_READ="$work/sifruno-read.json" \
  go test ./internal/hostaccounts -run TestProofUserINILines -count=1 > "$work/reader-test.txt" 2>&1)
python3 -I $proof/php_read.py $proof/corpus.json "$work/php-read.json"
python3 -I $proof/compare.py $proof/corpus.json "$work/sifruno-read.json" "$work/php-read.json" | sed 's/^/  /'

say
say "## 5. PHP_VALUE stays in a PHP-FPM worker after the request that set it"
kill -QUIT "$(cat $P/fpm.pid)"; sleep 1.5; php-fpm8.3 -y $P/fpm.conf -D; sleep 1.5
fresh=$(curl -s -H 'Host: diff.example.test' 'http://127.0.0.1:8090/index.php?n=memory_limit')
for i in 1 2 3 4; do curl -s -o /dev/null -H 'Host: blog.example.test' http://127.0.0.1:8089/index.php; done
sleep 1.2
after=$(curl -s -H 'Host: diff.example.test' 'http://127.0.0.1:8090/index.php?n=memory_limit')
say "  a fresh PHP-FPM, the site with no PHP_VALUE: $fresh"
say "  after four of the blog's requests, the same: $after"
say "  (the copy carries a site's own PHP_VALUE only, never what another site's left in a worker)"

kill -QUIT "$(cat $P/nginx.pid)" "$(cat $P/fpm.pid)"
