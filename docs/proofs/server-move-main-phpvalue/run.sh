#!/usr/bin/env bash
# Proof: a mod_php website carries the PHP lines of Apache's main server
# under its virtual host's, as mod_php applied them; AddType hands PHP files
# to mod_php; and a Plesk domain's own PHP-FPM takes the PHP version its
# systemd unit runs, while its php.ini is named, not carried.
#
# Each Apache case is a real Apache 2.4 with mod_php 8.3 below a folder of
# its own, with one website, blog.test, whose index.php prints what PHP
# applied (ini_get, and whether ini_set took). The Plesk case lays out a
# domain's php-fpm.conf, php.ini and systemd unit below a root of its own,
# and runs a real PHP-FPM 8.3 as the unit runs it, behind Apache's
# mod_proxy_fcgi. Beside each, parser_test.go.txt prints what the move's
# own code makes of the same files and checks it against what PHP applied.
#
# Run as root in a throwaway Ubuntu 24.04 container or VM with apache2,
# libapache2-mod-php8.3, php8.3-fpm, curl, python3 and Go:
#   bash run.sh /path/to/the/repository /path/to/an/empty/work/folder
# The work folder must be one the user nobody may enter (Apache's and
# PHP-FPM's children run as nobody): below /tmp, not below a private
# folder. Every Apache runs with `apache2 -f` on its own PidFile,
# DefaultRuntimeDir, Mutex, logs and a free loopback port, and PHP-FPM
# with its own configuration and pid file; nothing in /etc is read for
# them or changed. Each process is stopped by the pid in its own pid
# file, and the run checks none is left. For the run it copies
# parser_test.go.txt into internal/sitesource/zz_proof_test.go, and
# removes it.
set -euo pipefail
repo=$(realpath "${1:?the repository}")
work=$(realpath -m "${2:?an empty work folder}")
here=$(cd "$(dirname "$0")" && pwd)
M=/usr/lib/apache2/modules
for b in /usr/sbin/apache2 /usr/sbin/php-fpm8.3 $M/libphp8.3.so $M/mod_mpm_prefork.so $M/mod_authz_core.so $M/mod_mime.so $M/mod_dir.so \
  $M/mod_proxy.so $M/mod_proxy_fcgi.so /etc/mime.types /usr/bin/curl /usr/bin/python3; do
  [ -e "$b" ] || { echo "$b is not installed" >&2; exit 1; }
done
dst=$repo/internal/sitesource/zz_proof_test.go
[ ! -e "$dst" ] || { echo "$dst is there already" >&2; exit 1; }
if [ -e "$work" ] && [ -n "$(ls -A "$work")" ]; then echo "$work is not empty" >&2; exit 1; fi
mkdir -p "$work" && chmod 755 "$work"
runuser -u nobody -- test -x "$work" || { echo "nobody may not enter $work" >&2; exit 1; }
cleanup() {
  set +e
  rm -f "$dst"
  for p in "$work"/apache/*/run/httpd.pid "$work"/plesk/apache/httpd.pid "$work"/plesk/run/php-fpm.pid; do
    [ -f "$p" ] && kill -TERM "$(cat "$p")" 2>/dev/null
  done
}
trap cleanup EXIT
cp "$here/parser_test.go.txt" "$dst"
umask 022

say() { printf '%s\n' "$*"; }
port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
stop() { # stop PIDFILE: stops the process by its pid file and waits for it
  local pid
  pid=$(cat "$1")
  kill -TERM "$pid"
  for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
  if kill -0 "$pid" 2>/dev/null; then say "still running: $pid"; else say "stopped $pid ($1)"; fi
}

# The page: ini_get of each setting, and for some whether ini_set took.
index='<?php
header("Content-Type: text/plain");
$try = ["memory_limit" => "300M", "max_execution_time" => "33", "default_socket_timeout" => "44", "display_errors" => "1", "precision" => "12"];
foreach (["max_input_vars", "memory_limit", "max_execution_time", "default_socket_timeout", "upload_max_filesize", "post_max_size", "max_file_uploads", "max_input_time", "display_errors", "precision", "session.save_handler", "session.save_path", "soap.wsdl_cache_dir"] as $n) {
    $line = $n . "=" . var_export(ini_get($n), true);
    if (isset($try[$n])) {
        $line .= " ini_set=" . (ini_set($n, $try[$n]) === false ? "refused" : "took");
    }
    echo $line, "\n";
}
'

say "## A mod_php website's PHP lines from Apache's main server, AddType, and a Plesk domain's own PHP-FPM version"
say "date: $(date -u +%FT%TZ)"
say "commit: $(git -C "$repo" rev-parse --short HEAD) ($(git -C "$repo" status --short | wc -l) changed files)"
apache2 -v | sed -n 1p | sed 's/^/  /'
say "  $(php-fpm8.3 -v | sed -n 1p)"

# --- Apache cases -----------------------------------------------------------
common() { # common BASE PORT
  cat <<C
ServerRoot $1/conf
ServerName localhost
Listen 127.0.0.1:$2
PidFile $1/run/httpd.pid
DefaultRuntimeDir $1/run
Mutex file:$1/run default
ErrorLog $1/logs/error.log
LogLevel warn
User nobody
Group nogroup
StartServers 1
MinSpareServers 1
MaxSpareServers 2
LoadModule mpm_prefork_module $M/mod_mpm_prefork.so
LoadModule authz_core_module $M/mod_authz_core.so
LoadModule mime_module $M/mod_mime.so
LoadModule dir_module $M/mod_dir.so
TypesConfig /etc/mime.types
DirectoryIndex index.php
IncludeOptional mods/*.load
IncludeOptional conf.d/*.conf
IncludeOptional sites/*.conf
C
}
mk() { # mk CASE PORT: the case's folders, main file and pages
  b=$work/apache/$1
  mkdir -p "$b/conf/mods" "$b/conf/conf.d" "$b/conf/sites" "$b/run" "$b/logs" "$b/www/blog/sub" "$b/other"
  common "$b" "$2" > "$b/conf/httpd.conf"
  printf 'LoadModule php_module %s/libphp8.3.so\n' "$M" > "$b/conf/mods/php8.3.load"
  printf '%s' "$index" > "$b/www/blog/index.php"
  printf '%s' "$index" > "$b/www/blog/sub/index.php"
}

# main: the main server's lines against the virtual host's.
p=$(port); mk main "$p"; b=$work/apache/main
cat > "$b/conf/conf.d/php.conf" <<C
# mod_php's handler, as Debian's php8.3.conf sets it.
<FilesMatch ".+\.ph(?:ar|p|tml)\$">
    SetHandler application/x-httpd-php
</FilesMatch>
# Session and WSDL cache lines inside <IfModule mod_php.c>, as RHEL's php.conf has them.
<IfModule mod_php.c>
    php_value session.save_handler "files"
    php_value session.save_path    "$b/sessions"
    php_value soap.wsdl_cache_dir  "$b/wsdlcache"
</IfModule>
<IfModule !mod_php.c>
    php_value max_input_time 99
</IfModule>
C
cat > "$b/conf/conf.d/admin.conf" <<C
php_value max_input_vars 1111
php_admin_value memory_limit 256M
php_value max_execution_time 11
<Directory $b/www>
    php_value max_execution_time 13
    php_value default_socket_timeout 14
    php_value upload_max_filesize 33M
    php_admin_flag display_errors off
</Directory>
<Directory $b/www/blog/sub>
    php_value post_max_size 44M
</Directory>
<Directory $b/other>
    php_value max_input_time 77
</Directory>
C
cat > "$b/conf/sites/blog.conf" <<C
<VirtualHost 127.0.0.1:$p>
    ServerName blog.test
    DocumentRoot $b/www/blog
    php_value max_input_vars 2222
    php_value memory_limit 512M
    php_value default_socket_timeout 22
    <Directory $b/www/blog>
        php_flag display_errors on
        php_value max_file_uploads 8
    </Directory>
</VirtualHost>
C
# The main server's section for the document root, read after the virtual host.
printf '<Directory %s/www/blog>\n    php_value max_file_uploads 9\n</Directory>\n' "$b" > "$b/conf/sites/zz-main.conf"
echo "$p" > "$b/port"

# addtype: AddType alone, in the main server, hands .php to mod_php.
p=$(port); mk addtype "$p"; b=$work/apache/addtype
printf 'AddType application/x-httpd-php .php\n' > "$b/conf/conf.d/php.conf"
printf '<VirtualHost 127.0.0.1:%s>\n    ServerName blog.test\n    DocumentRoot %s/www/blog\n    php_value max_input_vars 3333\n</VirtualHost>\n' "$p" "$b" > "$b/conf/sites/blog.conf"
echo "$p" > "$b/port"

# vhostaddtype: the virtual host's own AddType.
p=$(port); mk vhostaddtype "$p"; b=$work/apache/vhostaddtype
printf '<VirtualHost 127.0.0.1:%s>\n    ServerName blog.test\n    DocumentRoot %s/www/blog\n    AddType application/x-httpd-php .php\n    php_value max_input_vars 4444\n</VirtualHost>\n' "$p" "$b" > "$b/conf/sites/blog.conf"
echo "$p" > "$b/port"
chmod -R a+rX "$work"

for c in main addtype vhostaddtype; do
  b=$work/apache/$c; p=$(cat "$b/port")
  say ""
  say "### Apache case $c (127.0.0.1:$p)"
  for f in "$b"/conf/conf.d/*.conf "$b"/conf/sites/*.conf; do [ -f "$f" ] || continue; say "--- ${f#"$work"/}"; sed "s|$work|W|g" "$f"; done
  apache2 -f "$b/conf/httpd.conf" -t 2>&1 | sed 's/^/  /'
  apache2 -f "$b/conf/httpd.conf" -t -D DUMP_INCLUDES > "$b/includes.txt" 2>&1
  apache2 -f "$b/conf/httpd.conf" -M > "$b/modules.txt" 2>/dev/null
  apache2 -f "$b/conf/httpd.conf" -k start
  for _ in $(seq 1 50); do [ -s "$b/run/httpd.pid" ] && break; sleep 0.1; done
  curl -sS --max-time 5 -H "Host: blog.test" "http://127.0.0.1:$p/index.php" > "$b/live-root.txt"
  curl -sS --max-time 5 -H "Host: blog.test" "http://127.0.0.1:$p/sub/index.php" > "$b/live-sub.txt"
  say "--- GET /index.php (what PHP applied)"; sed "s|$work|W|g" "$b/live-root.txt" | sed 's/^/  /'
  if [ "$c" = main ]; then say "--- GET /sub/index.php"; sed "s|$work|W|g" "$b/live-sub.txt" | sed 's/^/  /'; fi
  stop "$b/run/httpd.pid" | sed "s|$work|W|g"
done

# --- Plesk case -------------------------------------------------------------
R=$work/plesk/root
sys=$R/var/www/vhosts/system/example.test
mkdir -p "$sys/etc" "$sys/logs" "$R/usr/lib/systemd/system" "$work/plesk/run" "$work/plesk/www" "$work/plesk/apache/run"
# The domain's php.ini, a whole php.ini as Plesk writes one (abbreviated).
cat > "$sys/etc/php.ini" <<'C'
[PHP]
default_socket_timeout = 50
display_errors = Off
engine = On
max_input_vars = 1234
memory_limit = 200M
precision = 10
short_open_tag = Off
C
# The domain's pool, in the shape Plesk writes it, with this run's folders.
cat > "$sys/etc/php-fpm.conf" <<C
[global]
error_log = $sys/logs/php-fpm_error.log
log_level = warning

[example.test]
prefix = $R/var/www/vhosts/system/\$pool
user = nobody
group = nogroup

listen = php-fpm.sock
listen.owner = nobody
listen.group = nogroup
listen.mode = 0660

chdir = /

; php.ini custom configuration directives
php_value[memory_limit] = 300M
php_admin_value[default_socket_timeout] = 70

pm = ondemand
pm.max_children = 2
pm.process_idle_timeout = 10s
C
# The unit Plesk writes for the domain's own PHP-FPM: it runs PHP 8.2.
cat > "$R/usr/lib/systemd/system/plesk-php82-fpm_example.test_7.service" <<'C'
[Unit]
Description=The PHP 8.2 FastCGI Process Manager for example.test
After=network.target

[Service]
Type=notify
ExecStart=/opt/plesk/php/8.2/sbin/php-fpm -c /var/www/vhosts/system/example.test/etc/php.ini --fpm-config /var/www/vhosts/system/example.test/etc/php-fpm.conf --nodaemonize
ExecReload=/bin/kill -USR2 $MAINPID

[Install]
WantedBy=multi-user.target
C
printf '%s' "$index" > "$work/plesk/www/index.php"
p=$(port)
cat > "$work/plesk/apache/httpd.conf" <<C
ServerRoot $work/plesk/apache
ServerName localhost
Listen 127.0.0.1:$p
PidFile $work/plesk/apache/httpd.pid
DefaultRuntimeDir $work/plesk/apache/run
Mutex file:$work/plesk/apache/run default
ErrorLog $work/plesk/apache/error.log
LogLevel warn
User nobody
Group nogroup
LoadModule mpm_prefork_module $M/mod_mpm_prefork.so
LoadModule authz_core_module $M/mod_authz_core.so
LoadModule dir_module $M/mod_dir.so
LoadModule proxy_module $M/mod_proxy.so
LoadModule proxy_fcgi_module $M/mod_proxy_fcgi.so
DocumentRoot $work/plesk/www
DirectoryIndex index.php
<FilesMatch \.php\$>
    SetHandler "proxy:unix:$sys/php-fpm.sock|fcgi://localhost"
</FilesMatch>
C
chmod -R a+rX "$work/plesk"
say ""
say "### Plesk case: a domain's own PHP-FPM (R = W/plesk/root)"
for f in "$sys/etc/php.ini" "$sys/etc/php-fpm.conf" "$R/usr/lib/systemd/system/plesk-php82-fpm_example.test_7.service"; do
  say "--- ${f#"$work"/}"; sed "s|$work|W|g" "$f"
done
say "--- PHP-FPM 8.3 started as the unit starts it (php-fpm -c ... --fpm-config ..., with --pid): its php.ini against the pool's lines"
php-fpm8.3 -c "$sys/etc/php.ini" --fpm-config "$sys/etc/php-fpm.conf" --pid "$work/plesk/run/php-fpm.pid" -t 2>&1 | sed "s|$work|W|g;s/^/  /"
php-fpm8.3 -c "$sys/etc/php.ini" --fpm-config "$sys/etc/php-fpm.conf" --pid "$work/plesk/run/php-fpm.pid"
apache2 -f "$work/plesk/apache/httpd.conf" -k start
for _ in $(seq 1 50); do [ -S "$sys/php-fpm.sock" ] && [ -s "$work/plesk/apache/httpd.pid" ] && break; sleep 0.1; done
curl -sS --max-time 5 "http://127.0.0.1:$p/index.php" > "$work/plesk/live.txt"
say "--- GET /index.php (what PHP-FPM applied)"; sed 's/^/  /' "$work/plesk/live.txt"
stop "$work/plesk/apache/httpd.pid" | sed "s|$work|W|g"
stop "$work/plesk/run/php-fpm.pid" | sed "s|$work|W|g"

# --- The move's own code on the same files -----------------------------------
say ""
say "### What the move's code makes of the same files (internal/sitesource, zz_proof_test.go)"
set +e
(cd "$repo" && PROOF_WORK=$work GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} go test -count=1 -v -run 'TestZZProof' ./internal/sitesource 2>&1) |
  sed "s|$work|W|g" | grep -v -E '^(=== RUN|=== CONT|=== PAUSE)' | sed -E 's/^ +zz_proof_test.go:[0-9]+: //'
code=${PIPESTATUS[0]}
set -e
rm -f "$dst"

say ""
say "### Processes left"
left=0
for q in $(pgrep -x 'apache2|php-fpm8.3' || true); do
  case "$(tr '\0' ' ' < /proc/"$q"/cmdline 2>/dev/null)" in *"$work"*) say "still running: $q"; left=1;; esac
done
[ $left = 0 ] && say "none: no apache2 or php-fpm8.3 process has the work folder in its command line"
say "go test exit: $code"
[ "$code" = 0 ] && [ $left = 0 ]
